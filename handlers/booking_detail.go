package handlers

import (
	"errors"
	"io"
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

type bookingSeatDetail struct {
	TripSeatID  int        `gorm:"column:trip_seat_id" json:"trip_seat_id"`
	SeatID      int        `gorm:"column:seat_id" json:"seat_id"`
	SeatNumber  string     `gorm:"column:seat_number" json:"seat_number"`
	Price       float64    `gorm:"column:price" json:"price"`
	IsActive    bool       `gorm:"column:is_active" json:"is_active"`
	CheckedInAt *time.Time `gorm:"column:checked_in_at" json:"checked_in_at"`
}

type SwaggerBookingDetails struct {
	Booking models.Booking      `json:"booking"`
	Seats   []bookingSeatDetail `json:"seats"`
}

type SwaggerCancellationRequest struct {
	Reason string `json:"reason"`
}

func (h *AuthHandler) bookingAccess(c *gin.Context) (string, int, bool) {
	userType, userID, ok := authIdentity(c)
	if !ok {
		return "", 0, false
	}
	if userType == userTypePassenger {
		return userType, userID, true
	}
	var staff models.Staff
	if err := h.db.WithContext(c.Request.Context()).First(&staff, "staff_id = ?", userID).Error; err != nil {
		bookingError(c, err)
		return "", 0, false
	}
	role, err := h.roleName(staff.RoleID)
	if err != nil {
		bookingError(c, err)
		return "", 0, false
	}
	if role != "STAFF" && role != "ADMIN" {
		pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Passenger, staff or administrator access required")
		return "", 0, false
	}
	return userType, userID, true
}

func bookingOwnerAllowed(booking models.Booking, userType string, userID int) bool {
	return userType == userTypeStaff || booking.PassengerID != nil && *booking.PassengerID == userID
}

// GetBookingByID includes seat details without exposing other passengers' bookings.
// @Summary Get Booking By ID
// @Description Access: Owner, STAFF or ADMIN.
// @Security BearerAuth
// @Tags Bookings
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=SwaggerBookingDetails} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings/{id} [get]
func (h *AuthHandler) GetBookingByID(c *gin.Context) {
	userType, userID, ok := h.bookingAccess(c)
	if !ok {
		return
	}
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	db := h.db.WithContext(c.Request.Context())
	var booking models.Booking
	var seats []bookingSeatDetail
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "SHARE"}).First(&booking, "booking_id = ?", id).Error; err != nil {
			return err
		}
		if !bookingOwnerAllowed(booking, userType, userID) {
			return gorm.ErrRecordNotFound
		}
		if booking.BookingStatus == models.BookingStatusPending && booking.ExpiresAt != nil && !booking.ExpiresAt.After(time.Now()) {
			var paymentCount int64
			if err := tx.Model(&models.Payment{}).Where("booking_id = ?", id).Count(&paymentCount).Error; err != nil {
				return err
			}
			if paymentCount == 0 {
				booking.BookingStatus = models.BookingStatusExpired
			}
		}
		return tx.Table("booking_seat").
			Select("trip_seat.trip_seat_id, seat.seat_id, seat.seat_number, booking_seat.price, booking_seat.is_active, booking_seat.checked_in_at").
			Joins("JOIN trip_seat ON trip_seat.trip_seat_id = booking_seat.trip_seat_id").
			Joins("JOIN seat ON seat.seat_id = trip_seat.seat_id").
			Where("booking_seat.booking_id = ?", id).
			Order("seat.seat_row, seat.seat_column, seat.seat_id").Scan(&seats).Error
	})
	if err != nil {
		bookingError(c, err)
		return
	}
	if seats == nil {
		seats = []bookingSeatDetail{}
	}
	pkg.OK(c, gin.H{"booking": booking, "seats": seats})
}

// CancelBooking never claims a refund unless it has already been reconciled.
// @Summary Cancel Booking
// @Description Access: Owner, STAFF or ADMIN.
// @Security BearerAuth
// @Description Cancellation requires at least 24 hours before departure. Unreconciled payments block cancellation; automated refunds are not implemented.
// @Tags Bookings
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerCancellationRequest false "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Booking} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings/{id}/cancel [post]
func (h *AuthHandler) CancelBooking(c *gin.Context) {
	userType, userID, ok := h.bookingAccess(c)
	if !ok {
		return
	}
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Reason string `json:"reason" binding:"max=255"`
	}
	if err := c.ShouldBindJSON(&req); err != nil && !errors.Is(err, io.EOF) {
		tripBadRequest(c, "Invalid cancellation reason")
		return
	}
	reason := strings.TrimSpace(req.Reason)
	db := config.DB.WithContext(c.Request.Context())
	var booking models.Booking
	err := db.Transaction(func(tx *gorm.DB) error {
		// Read the trip ID first, then acquire locks in the same order as trip cancellation.
		var reference models.Booking
		if err := tx.Select("booking_id", "trip_id", "passenger_id").First(&reference, "booking_id = ?", id).Error; err != nil {
			return err
		}
		if !bookingOwnerAllowed(reference, userType, userID) {
			return gorm.ErrRecordNotFound
		}
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", reference.TripID).Error; err != nil {
			return err
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&booking, "booking_id = ?", id).Error; err != nil {
			return err
		}
		if !bookingOwnerAllowed(booking, userType, userID) {
			return gorm.ErrRecordNotFound
		}
		if booking.BookingStatus == models.BookingStatusCancelled {
			return nil
		}
		now := time.Now()
		if trip.Status != models.TripStatusScheduled || trip.DepartureDatetime.Before(now.Add(24*time.Hour)) {
			return newAuthErr(http.StatusConflict, "CANCELLATION_CUTOFF", "Bookings can only be cancelled at least 24 hours before departure")
		}
		if booking.BookingStatus != models.BookingStatusPending && booking.BookingStatus != models.BookingStatusConfirmed {
			return newAuthErr(http.StatusConflict, "BOOKING_NOT_CANCELLABLE", "Booking cannot be cancelled in its current state")
		}
		var payments []models.Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("booking_id = ?", id).Find(&payments).Error; err != nil {
			return err
		}
		for _, payment := range payments {
			if payment.PaymentStatus != models.PaymentStatusFailed && payment.PaymentStatus != models.PaymentStatusRefunded {
				return newAuthErr(http.StatusConflict, "REFUND_INTEGRATION_REQUIRED", "Payment must be reconciled or refunded before cancellation")
			}
		}
		if booking.BookingStatus == models.BookingStatusPending && booking.ExpiresAt != nil && !booking.ExpiresAt.After(now) && len(payments) == 0 {
			return newAuthErr(http.StatusConflict, "BOOKING_EXPIRED", "Expired bookings cannot be cancelled")
		}
		var seatIDs []int
		if err := tx.Model(&models.BookingSeat{}).Where("booking_id = ? AND is_active = ?", id, true).Pluck("trip_seat_id", &seatIDs).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.BookingSeat{}).Where("booking_id = ? AND is_active = ?", id, true).Update("is_active", false).Error; err != nil {
			return err
		}
		if len(seatIDs) > 0 {
			if err := tx.Model(&models.TripSeat{}).
				Where("trip_id = ? AND trip_seat_id IN ?", trip.TripID, seatIDs).
				Where("NOT EXISTS (SELECT 1 FROM booking_seat WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = ?)", true).
				Updates(map[string]any{"status": models.TripSeatStatusAvailable, "held_by_passenger_id": nil, "hold_expires_at": nil}).Error; err != nil {
				return err
			}
		}
		updates := map[string]any{"booking_status": models.BookingStatusCancelled, "cancelled_at": now, "cancel_reason": reason}
		if err := tx.Model(&booking).Updates(updates).Error; err != nil {
			return err
		}
		if booking.PassengerID != nil {
			notification := models.Notification{PassengerID: booking.PassengerID, BookingID: &booking.BookingID,
				TripID: &trip.TripID, Title: "Booking cancelled", Message: "Your booking " + booking.BookingCode + " was cancelled."}
			if err := tx.Create(&notification).Error; err != nil {
				return err
			}
		}
		return tx.First(&booking, "booking_id = ?", id).Error
	})
	if err != nil {
		bookingError(c, err)
		return
	}
	pkg.OK(c, booking)
}
