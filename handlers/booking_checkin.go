package handlers

import (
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

type SwaggerCheckInRequest struct {
	BookingCode string `json:"booking_code" binding:"required"`
}

type SwaggerCheckInResult struct {
	BookingID   int       `json:"booking_id"`
	BookingCode string    `json:"booking_code"`
	CheckedInAt time.Time `json:"checked_in_at"`
}

// CheckInBooking checks every active seat together and restricts drivers to their own trip.
// @Summary Check In Booking
// @Description Access: STAFF, ADMIN or assigned DRIVER.
// @Security BearerAuth
// @Description Use a booking code to check in all active seats on a confirmed booking.
// @Tags Bookings
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerCheckInRequest true "Request body"
// @Success 200 {object} pkg.Response{data=SwaggerCheckInResult} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/bookings/check-in [post]
func (h *AuthHandler) CheckInBooking(c *gin.Context) {
	userType, userID, ok := authIdentity(c)
	if !ok {
		return
	}
	if userType != userTypeStaff {
		pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Staff or driver access required")
		return
	}
	var staff models.Staff
	if err := h.db.WithContext(c.Request.Context()).First(&staff, "staff_id = ?", userID).Error; err != nil {
		bookingError(c, err)
		return
	}
	role, err := h.roleName(staff.RoleID)
	if err != nil {
		bookingError(c, err)
		return
	}
	if role != "STAFF" && role != "ADMIN" && role != roleDriver {
		pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Staff or driver access required")
		return
	}
	var req struct {
		BookingCode string `json:"booking_code"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || len(strings.TrimSpace(req.BookingCode)) == 0 || len(strings.TrimSpace(req.BookingCode)) > 20 {
		tripBadRequest(c, "booking_code is required")
		return
	}
	code := strings.TrimSpace(req.BookingCode)
	var booking models.Booking
	var checkedInAt time.Time
	err = config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var reference models.Booking
		if err := tx.Select("booking_id", "trip_id").First(&reference, "booking_code = ?", code).Error; err != nil {
			return err
		}
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", reference.TripID).Error; err != nil {
			return err
		}
		if role == roleDriver && trip.DriverID != userID {
			return gorm.ErrRecordNotFound
		}
		if trip.Status != models.TripStatusScheduled && trip.Status != models.TripStatusBoarding && trip.Status != models.TripStatusOngoing {
			return newAuthErr(http.StatusConflict, "TRIP_NOT_BOARDING", "This trip cannot accept check-ins")
		}
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&booking, "booking_id = ?", reference.BookingID).Error; err != nil {
			return err
		}
		if booking.BookingStatus != models.BookingStatusConfirmed {
			return newAuthErr(http.StatusConflict, "BOOKING_NOT_CONFIRMED", "Only confirmed bookings can be checked in")
		}
		var mismatched int64
		if err := tx.Table("booking_seat").Joins("JOIN trip_seat ON trip_seat.trip_seat_id = booking_seat.trip_seat_id").
			Where("booking_seat.booking_id = ? AND booking_seat.is_active = ? AND trip_seat.trip_id <> ?", booking.BookingID, true, trip.TripID).
			Count(&mismatched).Error; err != nil {
			return err
		}
		if mismatched != 0 {
			return newAuthErr(http.StatusConflict, "INVALID_BOOKING_SEATS", "Booking contains seats belonging to a different trip")
		}
		var seats []models.BookingSeat
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("booking_id = ? AND is_active = ?", booking.BookingID, true).Find(&seats).Error; err != nil {
			return err
		}
		if len(seats) == 0 {
			return newAuthErr(http.StatusConflict, "BOOKING_HAS_NO_SEATS", "Booking has no active seats")
		}
		for _, seat := range seats {
			if seat.CheckedInAt != nil {
				return newAuthErr(http.StatusConflict, "ALREADY_CHECKED_IN", "Booking has already been checked in")
			}
		}
		checkedInAt = time.Now()
		return tx.Model(&models.BookingSeat{}).
			Where("booking_id = ? AND is_active = ?", booking.BookingID, true).Update("checked_in_at", checkedInAt).Error
	})
	if err != nil {
		bookingError(c, err)
		return
	}
	pkg.OK(c, gin.H{"booking_id": booking.BookingID, "booking_code": booking.BookingCode, "checked_in_at": checkedInAt})
}
