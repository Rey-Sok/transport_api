package handlers

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log"
	"math"
	"net/http"
	"strings"
	"time"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type bookingCreateRequest struct {
	TripID         int   `json:"trip_id"`
	SeatIDs        []int `json:"seat_ids"`
	BoardingStopID int   `json:"boarding_stop_id"`
	DropoffStopID  int   `json:"dropoff_stop_id"`
}

// Pending payments cannot be expired locally until the provider is reconciled.
const bookingExpiredSQL = `booking.booking_status = 'pending' AND booking.expires_at IS NOT NULL AND booking.expires_at <= CURRENT_TIMESTAMP
	AND NOT EXISTS (SELECT 1 FROM payments WHERE payments.booking_id = booking.booking_id)`

const bookingEffectiveStatusSQL = `CASE WHEN ` + bookingExpiredSQL + ` THEN 'expired' ELSE booking.booking_status END`

const bookingFieldsSQL = `booking.booking_id, booking.passenger_id, booking.staff_id, booking.trip_id,
	booking.boarding_stop_id, booking.dropoff_stop_id, booking.passenger_name, booking.passenger_phone,
	booking.booking_code, booking.qr_code, booking.total_amount, ` + bookingEffectiveStatusSQL + ` AS booking_status,
	booking.booking_date, booking.expires_at, booking.cancelled_at, booking.cancel_reason`

const activeBookingSeatSQL = `SELECT 1 FROM booking_seat
	JOIN booking ON booking.booking_id = booking_seat.booking_id
	WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = true
	AND NOT (` + bookingExpiredSQL + `)`

func bookingError(c *gin.Context, err error) {
	var ae *authError
	switch {
	case errors.As(err, &ae):
		pkg.Fail(c, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, gorm.ErrRecordNotFound):
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Booking or related record not found")
	default:
		log.Printf("booking: %v", err)
		pkg.Fail(c, http.StatusInternalServerError, "BOOKING_ERROR", "Booking operation failed")
	}
}

func bookingRequestValid(req bookingCreateRequest) bool {
	if !validTripID(req.TripID) || !validTripID(req.BoardingStopID) ||
		!validTripID(req.DropoffStopID) || req.BoardingStopID == req.DropoffStopID ||
		len(req.SeatIDs) == 0 || len(req.SeatIDs) > maxVehicleSeats {
		return false
	}
	seen := make(map[int]bool, len(req.SeatIDs))
	for _, id := range req.SeatIDs {
		if !validTripID(id) || seen[id] {
			return false
		}
		seen[id] = true
	}
	return true
}

// expireUnpaidBookings is called while the trip row is locked. Payments require
// provider reconciliation and are deliberately never expired here.
func expireUnpaidBookings(tx *gorm.DB, tripID int, now time.Time) error {
	var ids []int
	if err := tx.Model(&models.Booking{}).
		Where("trip_id = ? AND booking_status = ? AND expires_at <= ?", tripID, models.BookingStatusPending, now).
		Where("NOT EXISTS (SELECT 1 FROM payments WHERE payments.booking_id = booking.booking_id)").
		Pluck("booking_id", &ids).Error; err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	if err := tx.Model(&models.Booking{}).Where("booking_id IN ?", ids).
		Update("booking_status", models.BookingStatusExpired).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.BookingSeat{}).Where("booking_id IN ?", ids).Update("is_active", false).Error; err != nil {
		return err
	}
	return tx.Model(&models.TripSeat{}).
		Where("trip_id = ? AND status = ? AND trip_seat_id IN (SELECT trip_seat_id FROM booking_seat WHERE booking_id IN ?)", tripID, models.TripSeatStatusHeld, ids).
		Where("NOT EXISTS (SELECT 1 FROM booking_seat WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = ?)", true).
		Updates(map[string]any{"status": models.TripSeatStatusAvailable, "held_by_passenger_id": nil, "hold_expires_at": nil}).Error
}

// CreateBooking attaches the passenger's unexpired holds to one pending booking.
// @Summary Create Booking
// @Description Access: PASSENGER.
// @Security BearerAuth
// @Description All seat IDs must be held by the passenger. boarding_stop_id and dropoff_stop_id are station IDs on the trip's route in boarding order. The pending booking expires at the earliest hold deadline; payment is a separate step.
// @Tags Bookings
// @Produce json
// @Accept json
// @Param request body handlers.bookingCreateRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.Booking} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings [post]
func CreateBooking(c *gin.Context) {
	passengerID, ok := holdPassengerID(c)
	if !ok {
		return
	}
	var req bookingCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil || !bookingRequestValid(req) {
		tripBadRequest(c, "Provide trip_id, distinct boarding and dropoff stops, and unique seat_ids")
		return
	}
	var codeBytes [9]byte
	if _, err := rand.Read(codeBytes[:]); err != nil {
		bookingError(c, err)
		return
	}
	code := strings.ToUpper(hex.EncodeToString(codeBytes[:]))
	var booking models.Booking
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", req.TripID).Error; err != nil {
			return err
		}
		now := time.Now()
		if trip.Status != models.TripStatusScheduled || !trip.DepartureDatetime.After(now) {
			return newAuthErr(http.StatusConflict, "TRIP_NOT_BOOKABLE", "Only future scheduled trips can be booked")
		}
		if err := expireUnpaidBookings(tx, req.TripID, now); err != nil {
			return err
		}
		var stops []models.Station
		if err := tx.Select("station_id", "route_id", "stop_order").
			Clauses(clause.Locking{Strength: "SHARE"}).
			Where("route_id = ? AND station_id IN ?", trip.RouteID, []int{req.BoardingStopID, req.DropoffStopID}).
			Order("station_id ASC").Find(&stops).Error; err != nil {
			return err
		}
		orders := make(map[int]int, len(stops))
		for _, stop := range stops {
			if stop.StopOrder == nil {
				return newAuthErr(http.StatusConflict, "INVALID_STOPS", "Station has no route order")
			}
			orders[stop.StationID] = *stop.StopOrder
		}
		if len(stops) != 2 || orders[req.BoardingStopID] >= orders[req.DropoffStopID] {
			return newAuthErr(http.StatusBadRequest, "INVALID_STOPS", "Stops must belong to the trip route and boarding must precede dropoff")
		}
		var seats []models.TripSeat
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("trip_id = ? AND seat_id IN ? AND status = ? AND held_by_passenger_id = ? AND hold_expires_at > ?",
				req.TripID, req.SeatIDs, models.TripSeatStatusHeld, passengerID, now).
			Where("NOT EXISTS (SELECT 1 FROM booking_seat WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = ?)", true).
			Order("trip_seat_id ASC").Find(&seats).Error; err != nil {
			return err
		}
		if len(seats) != len(req.SeatIDs) {
			return newAuthErr(http.StatusConflict, "HOLDS_INVALID", "Every selected seat must have an unexpired hold owned by the passenger")
		}
		expires := *seats[0].HoldExpiresAt
		for _, seat := range seats[1:] {
			if seat.HoldExpiresAt.Before(expires) {
				expires = *seat.HoldExpiresAt
			}
		}
		if !expires.After(time.Now()) {
			return newAuthErr(http.StatusConflict, "HOLDS_EXPIRED", "Seat holds expired before the booking could be created")
		}
		if err := tx.Model(&models.TripSeat{}).Where("trip_id = ? AND seat_id IN ?", trip.TripID, req.SeatIDs).
			Update("hold_expires_at", expires).Error; err != nil {
			return err
		}
		total := math.Round(trip.FinalPrice*100) * float64(len(seats)) / 100
		if !validTripMoney(total, 99999999.99) {
			return newAuthErr(http.StatusBadRequest, "AMOUNT_INVALID", "Booking amount exceeds the supported limit")
		}
		booking = models.Booking{PassengerID: &passengerID, TripID: trip.TripID, BoardingStopID: &req.BoardingStopID,
			DropoffStopID: &req.DropoffStopID, BookingCode: code, TotalAmount: total,
			BookingStatus: models.BookingStatusPending, ExpiresAt: &expires}
		if err := tx.Create(&booking).Error; err != nil {
			return err
		}
		links := make([]models.BookingSeat, 0, len(seats))
		for _, seat := range seats {
			links = append(links, models.BookingSeat{BookingID: booking.BookingID, TripSeatID: seat.TripSeatID, Price: trip.FinalPrice, IsActive: true})
		}
		return tx.CreateInBatches(links, 500).Error
	})
	if err != nil {
		bookingError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, booking)
}

func validBookingStatus(s string) bool {
	switch models.BookingStatus(s) {
	case models.BookingStatusPending, models.BookingStatusConfirmed, models.BookingStatusCancelled, models.BookingStatusCompleted, models.BookingStatusExpired:
		return true
	}
	return false
}

// GetMyBookings returns only the authenticated passenger's booking history.
// @Summary Get My Bookings
// @Description Access: PASSENGER.
// @Security BearerAuth
// @Tags Bookings
// @Produce json
// @Param status query string false "Status filter"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Booking} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings/my [get]
func GetMyBookings(c *gin.Context) {
	passengerID, ok := holdPassengerID(c)
	if !ok {
		return
	}
	page, ok := staffPage(c)
	if !ok {
		return
	}
	status := strings.ToLower(c.Query("status"))
	if status != "" && !validBookingStatus(status) {
		tripBadRequest(c, "Invalid booking status")
		return
	}
	query := config.DB.WithContext(c.Request.Context()).Model(&models.Booking{}).Where("passenger_id = ?", passengerID)
	if status != "" {
		query = query.Where("("+bookingEffectiveStatusSQL+") = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		bookingError(c, err)
		return
	}
	var bookings []models.Booking
	if err := query.Select(bookingFieldsSQL).Order("booking_date DESC, booking_id DESC").Limit(page.Limit()).Offset(page.Offset()).Find(&bookings).Error; err != nil {
		bookingError(c, err)
		return
	}
	if bookings == nil {
		bookings = []models.Booking{}
	}
	pkg.OKWithMeta(c, bookings, pkg.NewMeta(page, total))
}

// GetAllBookings provides staff with a filtered booking list.
// @Summary Get All Bookings
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Description Date filters the departure day in Cambodia.
// @Tags Bookings
// @Produce json
// @Param trip_id query integer false "trip id"
// @Param date query string false "Date in YYYY-MM-DD, Cambodia time"
// @Param status query string false "Status filter"
// @Param booking_code query string false "Exact booking code"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Booking} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings [get]
func GetAllBookings(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	tripID, ok := tripQueryID(c, "trip_id", false)
	if !ok {
		return
	}
	status := strings.ToLower(c.Query("status"))
	if status != "" && !validBookingStatus(status) {
		tripBadRequest(c, "Invalid booking status")
		return
	}
	query := config.DB.WithContext(c.Request.Context()).Table("booking").
		Joins("JOIN trip ON trip.trip_id = booking.trip_id")
	if tripID != 0 {
		query = query.Where("booking.trip_id = ?", tripID)
	}
	if status != "" {
		query = query.Where("("+bookingEffectiveStatusSQL+") = ?", status)
	}
	if code := strings.TrimSpace(c.Query("booking_code")); code != "" {
		query = query.Where("booking.booking_code = ?", code)
	}
	if date := c.Query("date"); date != "" {
		start, end, err := tripDay(date)
		if err != nil {
			tripBadRequest(c, "date must use YYYY-MM-DD")
			return
		}
		query = query.Where("trip.departure_datetime >= ? AND trip.departure_datetime < ?", start, end)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		bookingError(c, err)
		return
	}
	var bookings []models.Booking
	if err := query.Select(bookingFieldsSQL).Order("booking.booking_date DESC, booking.booking_id DESC").
		Limit(page.Limit()).Offset(page.Offset()).Scan(&bookings).Error; err != nil {
		bookingError(c, err)
		return
	}
	if bookings == nil {
		bookings = []models.Booking{}
	}
	pkg.OKWithMeta(c, bookings, pkg.NewMeta(page, total))
}
