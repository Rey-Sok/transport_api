package handlers

import (
	"net/http"
	"time"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const seatHoldDuration = 10 * time.Minute

type holdSeatsRequest struct {
	SeatIDs []int `json:"seat_ids"`
}

type SwaggerHoldResult struct {
	SeatIDs   []int     `json:"seat_ids"`
	ExpiresAt time.Time `json:"expires_at"`
}

type SwaggerReleaseResult struct {
	Released int64 `json:"released"`
}

func holdPassengerID(c *gin.Context) (int, bool) {
	userType, id, ok := authIdentity(c)
	if !ok {
		return 0, false
	}
	if userType != userTypePassenger {
		pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Passenger access required")
		return 0, false
	}
	return id, true
}

// HoldTripSeats locks the trip before conditionally claiming every selected seat.
// @Summary Hold Trip Seats
// @Description Access: PASSENGER.
// @Security BearerAuth
// @Description Hold all requested seat IDs atomically for 10 minutes or until departure, whichever is earlier.
// @Tags Bookings
// @Produce json
// @Accept json
// @Param request body handlers.holdSeatsRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=SwaggerHoldResult} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id}/seats/hold [post]
func HoldTripSeats(c *gin.Context) {
	passengerID, ok := holdPassengerID(c)
	if !ok {
		return
	}
	id, ok := tripID(c)
	if !ok {
		return
	}
	var req holdSeatsRequest
	if err := c.ShouldBindJSON(&req); err != nil || len(req.SeatIDs) == 0 || len(req.SeatIDs) > maxVehicleSeats {
		tripBadRequest(c, "seat_ids must contain between 1 and 10000 unique seat IDs")
		return
	}
	seen := make(map[int]bool, len(req.SeatIDs))
	for _, seatID := range req.SeatIDs {
		if !validTripID(seatID) || seen[seatID] {
			tripBadRequest(c, "seat_ids must contain positive, unique seat IDs")
			return
		}
		seen[seatID] = true
	}
	var expires time.Time
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", id).Error; err != nil {
			return err
		}
		now := time.Now()
		if trip.Status != models.TripStatusScheduled || !trip.DepartureDatetime.After(now) {
			return newAuthErr(http.StatusConflict, "TRIP_NOT_BOOKABLE", "Only future scheduled trips can be booked")
		}
		if err := expireUnpaidBookings(tx, id, now); err != nil {
			return err
		}
		expires = now.Add(seatHoldDuration)
		if trip.DepartureDatetime.Before(expires) {
			expires = trip.DepartureDatetime
		}
		// Existing active booking-seat links must be reconciled before a seat is reused.
		result := tx.Model(&models.TripSeat{}).
			Where("trip_id = ? AND seat_id IN ?", id, req.SeatIDs).
			Where("(status = ? OR (status = ? AND hold_expires_at IS NOT NULL AND hold_expires_at <= ?))",
				models.TripSeatStatusAvailable, models.TripSeatStatusHeld, now).
			Where("NOT EXISTS (SELECT 1 FROM booking_seat WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = ?)", true).
			Updates(map[string]any{"status": models.TripSeatStatusHeld, "held_by_passenger_id": passengerID, "hold_expires_at": expires})
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected != int64(len(req.SeatIDs)) {
			return newAuthErr(http.StatusConflict, "SEATS_UNAVAILABLE", "One or more selected seats are unavailable")
		}
		return nil
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, gin.H{"seat_ids": req.SeatIDs, "expires_at": expires})
}

// ReleaseTripSeatHolds never releases seats already attached to an active booking.
// @Summary Release Trip Seat Holds
// @Description Access: PASSENGER.
// @Security BearerAuth
// @Tags Bookings
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=SwaggerReleaseResult} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id}/seats/hold [delete]
func ReleaseTripSeatHolds(c *gin.Context) {
	passengerID, ok := holdPassengerID(c)
	if !ok {
		return
	}
	id, ok := tripID(c)
	if !ok {
		return
	}
	var released int64
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", id).Error; err != nil {
			return err
		}
		result := tx.Model(&models.TripSeat{}).
			Where("trip_id = ? AND status = ? AND held_by_passenger_id = ?", id, models.TripSeatStatusHeld, passengerID).
			Where("NOT EXISTS (SELECT 1 FROM booking_seat WHERE booking_seat.trip_seat_id = trip_seat.trip_seat_id AND booking_seat.is_active = ?)", true).
			Updates(map[string]any{"status": models.TripSeatStatusAvailable, "held_by_passenger_id": nil, "hold_expires_at": nil})
		released = result.RowsAffected
		return result.Error
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, gin.H{"released": released})
}
