package handlers

import (
	"errors"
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

type driverPassenger struct {
	BookingID        int                   `gorm:"column:booking_id" json:"booking_id"`
	BookingCode      string                `gorm:"column:booking_code" json:"booking_code"`
	PassengerID      *int                  `gorm:"column:passenger_id" json:"passenger_id,omitempty"`
	PassengerName    string                `gorm:"column:passenger_name" json:"passenger_name"`
	PassengerPhone   *string               `gorm:"column:passenger_phone" json:"passenger_phone,omitempty"`
	BoardingStopID   *int                  `gorm:"column:boarding_stop_id" json:"boarding_stop_id,omitempty"`
	BoardingStopName *string               `gorm:"column:boarding_stop_name" json:"boarding_stop_name,omitempty"`
	DropoffStopID    *int                  `gorm:"column:dropoff_stop_id" json:"dropoff_stop_id,omitempty"`
	DropoffStopName  *string               `gorm:"column:dropoff_stop_name" json:"dropoff_stop_name,omitempty"`
	Seats            []driverPassengerSeat `gorm:"-" json:"seats"`
}

type driverPassengerSeat struct {
	BookingSeatID int        `gorm:"column:booking_seat_id" json:"booking_seat_id"`
	BookingID     int        `gorm:"column:booking_id" json:"-"`
	TripID        int        `gorm:"column:trip_id" json:"-"`
	SeatID        int        `gorm:"column:seat_id" json:"seat_id"`
	SeatNumber    string     `gorm:"column:seat_number" json:"seat_number"`
	SeatRow       int        `gorm:"column:seat_row" json:"seat_row"`
	SeatColumn    int        `gorm:"column:seat_column" json:"seat_column"`
	CheckedInAt   *time.Time `gorm:"column:checked_in_at" json:"checked_in_at"`
	CheckedIn     bool       `gorm:"-" json:"checked_in"`
}

// RequireDriver checks the current database role and driver record, not a stale token role.
func (h *AuthHandler) RequireDriver() gin.HandlerFunc {
	return func(c *gin.Context) {
		userType, id, ok := authIdentity(c)
		if !ok {
			c.Abort()
			return
		}
		if userType != userTypeStaff {
			pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Driver access required")
			c.Abort()
			return
		}
		var staff models.Staff
		if err := h.db.WithContext(c.Request.Context()).First(&staff, "staff_id = ?", id).Error; err != nil {
			tripError(c, err)
			c.Abort()
			return
		}
		role, err := h.roleName(staff.RoleID)
		if err != nil {
			tripError(c, err)
			c.Abort()
			return
		}
		if staff.Status != models.AccountStatusActive || !strings.EqualFold(role, roleDriver) {
			pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Driver access required")
			c.Abort()
			return
		}
		var driver models.Driver
		if err := h.db.WithContext(c.Request.Context()).Select("staff_id").First(&driver, "staff_id = ?", id).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Driver access required")
			} else {
				tripError(c, err)
			}
			c.Abort()
			return
		}
		c.Next()
	}
}

// GetMyTrips defaults to the beginning of today in Cambodia and includes future trips.
// @Summary Get My Trips
// @Description Access: DRIVER.
// @Security BearerAuth
// @Tags Driver trips
// @Produce json
// @Param date query string false "Date in YYYY-MM-DD, Cambodia time"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/driver/trips [get]
func GetMyTrips(c *gin.Context) {
	_, driverID, ok := authIdentity(c)
	if !ok {
		return
	}
	page, ok := staffPage(c)
	if !ok {
		return
	}
	date := c.Query("date")
	explicitDate := date != ""
	if !explicitDate {
		zone, err := time.LoadLocation("Asia/Phnom_Penh")
		if err != nil {
			tripError(c, err)
			return
		}
		date = time.Now().In(zone).Format("2006-01-02")
	}
	start, end, err := tripDay(date)
	if err != nil {
		tripBadRequest(c, "date must use YYYY-MM-DD")
		return
	}
	query := config.DB.WithContext(c.Request.Context()).Model(&models.Trip{}).
		Where("driver_id = ? AND departure_datetime >= ?", driverID, start)
	if explicitDate {
		query = query.Where("departure_datetime < ?", end)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		tripError(c, err)
		return
	}
	var trips []models.Trip
	if err := query.Order("departure_datetime ASC, trip_id ASC").Limit(page.Limit()).Offset(page.Offset()).Find(&trips).Error; err != nil {
		tripError(c, err)
		return
	}
	if trips == nil {
		trips = []models.Trip{}
	}
	pkg.OKWithMeta(c, trips, pkg.NewMeta(page, total))
}

// @Summary Get Trip Passengers
// @Description Access: DRIVER.
// @Security BearerAuth
// @Tags Driver trips
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]driverPassenger} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/driver/trips/{id}/passengers [get]
func GetTripPassengers(c *gin.Context) {
	_, driverID, ok := authIdentity(c)
	if !ok {
		return
	}
	id, ok := tripID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var passengers []driverPassenger
	err := db.Transaction(func(tx *gorm.DB) error {
		var trip models.Trip
		// Hold a shared lock so reassignment cannot occur between the ownership check and read.
		if err := tx.Select("trip_id").Clauses(clause.Locking{Strength: "SHARE"}).
			First(&trip, "trip_id = ? AND driver_id = ?", id, driverID).Error; err != nil {
			return err
		}
		if err := tx.Table("booking").
			Select(`booking.booking_id, booking.booking_code, booking.passenger_id,
				COALESCE(NULLIF(booking.passenger_name, ''), NULLIF(CONCAT_WS(' ', passenger.first_name, passenger.last_name), ''), '') AS passenger_name,
				COALESCE(booking.passenger_phone, passenger.phone_number) AS passenger_phone,
				booking.boarding_stop_id, boarding.stop_name AS boarding_stop_name,
				booking.dropoff_stop_id, dropoff.stop_name AS dropoff_stop_name`).
			Joins("LEFT JOIN passenger ON passenger.passenger_id = booking.passenger_id").
			Joins("LEFT JOIN station AS boarding ON boarding.station_id = booking.boarding_stop_id").
			Joins("LEFT JOIN station AS dropoff ON dropoff.station_id = booking.dropoff_stop_id").
			Where("booking.trip_id = ? AND booking.booking_status = ?", id, models.BookingStatusConfirmed).
			Order("booking.booking_id ASC").Scan(&passengers).Error; err != nil {
			return err
		}
		if passengers == nil {
			passengers = []driverPassenger{}
		}
		bookingIDs := make([]int, 0, len(passengers))
		index := make(map[int]int, len(passengers))
		for i := range passengers {
			passengers[i].Seats = []driverPassengerSeat{}
			bookingIDs = append(bookingIDs, passengers[i].BookingID)
			index[passengers[i].BookingID] = i
		}
		if len(bookingIDs) == 0 {
			return nil
		}
		var seats []driverPassengerSeat
		if err := tx.Table("booking_seat").
			Select("booking_seat.booking_seat_id, booking_seat.booking_id, booking_seat.checked_in_at, trip_seat.trip_id, seat.seat_id, seat.seat_number, seat.seat_row, seat.seat_column").
			Joins("JOIN trip_seat ON trip_seat.trip_seat_id = booking_seat.trip_seat_id").
			Joins("JOIN seat ON seat.seat_id = trip_seat.seat_id").
			Where("booking_seat.booking_id IN ? AND booking_seat.is_active = ?", bookingIDs, true).
			Order("seat.seat_row ASC, seat.seat_column ASC, seat.seat_id ASC").Scan(&seats).Error; err != nil {
			return err
		}
		for _, seat := range seats {
			if seat.TripID != id {
				return errors.New("booking seat references a different trip")
			}
			seat.CheckedIn = seat.CheckedInAt != nil
			i := index[seat.BookingID]
			passengers[i].Seats = append(passengers[i].Seats, seat)
		}
		return nil
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, passengers)
}

// driverTripResources locks rows in the same order used by trip scheduling.
func driverTripResources(tx *gorm.DB, trip models.Trip, starting bool) (models.Vehicle, models.Driver, error) {
	var vehicle models.Vehicle
	var driver models.Driver
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&vehicle, "vehicle_id = ?", trip.VehicleID).Error; err != nil {
		return vehicle, driver, err
	}
	var staff models.Staff
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", trip.DriverID).Error; err != nil {
		return vehicle, driver, err
	}
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&driver, "staff_id = ?", trip.DriverID).Error; err != nil {
		return vehicle, driver, err
	}
	var role models.Role
	if err := tx.First(&role, "role_id = ?", staff.RoleID).Error; err != nil {
		return vehicle, driver, err
	}
	if staff.Status != models.AccountStatusActive || !strings.EqualFold(strings.TrimSpace(role.RoleName), roleDriver) {
		return vehicle, driver, newAuthErr(http.StatusForbidden, "FORBIDDEN", "Driver access required")
	}
	if starting && (vehicle.Status != models.VehicleStatusAvailable || driver.Status != models.DriverStatusAvailable) {
		return vehicle, driver, newAuthErr(http.StatusConflict, "RESOURCE_UNAVAILABLE", "Driver or vehicle is not available")
	}
	return vehicle, driver, nil
}

// @Summary Start Trip
// @Description Access: DRIVER.
// @Security BearerAuth
// @Tags Driver trips
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/driver/trips/{id}/start [post]
func StartTrip(c *gin.Context) {
	_, driverID, ok := authIdentity(c)
	if !ok {
		return
	}
	id, ok := tripID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&trip, "trip_id = ? AND driver_id = ?", id, driverID).Error; err != nil {
			return err
		}
		if trip.Status != models.TripStatusScheduled && trip.Status != models.TripStatusBoarding {
			return newAuthErr(http.StatusConflict, "INVALID_TRIP_STATUS", "Only scheduled or boarding trips can be started")
		}
		vehicle, driver, err := driverTripResources(tx, trip, true)
		if err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Trip{}).
			Where("trip_id <> ? AND status = ? AND (driver_id = ? OR vehicle_id = ?)", id, models.TripStatusOngoing, driverID, trip.VehicleID).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "RESOURCE_IN_USE", "Driver or vehicle is already on an ongoing trip")
		}
		if err := tx.Model(&driver).Update("status", models.DriverStatusOnTrip).Error; err != nil {
			return err
		}
		if err := tx.Model(&vehicle).Update("status", models.VehicleStatusOnTrip).Error; err != nil {
			return err
		}
		if err := tx.Model(&trip).Update("status", models.TripStatusOngoing).Error; err != nil {
			return err
		}
		return tx.First(&trip, "trip_id = ?", id).Error
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, trip)
}

// @Summary Complete Trip
// @Description Access: DRIVER.
// @Security BearerAuth
// @Tags Driver trips
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/driver/trips/{id}/complete [post]
func CompleteTrip(c *gin.Context) {
	_, driverID, ok := authIdentity(c)
	if !ok {
		return
	}
	id, ok := tripID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&trip, "trip_id = ? AND driver_id = ?", id, driverID).Error; err != nil {
			return err
		}
		if trip.Status != models.TripStatusOngoing {
			return newAuthErr(http.StatusConflict, "INVALID_TRIP_STATUS", "Only ongoing trips can be completed")
		}
		vehicle, driver, err := driverTripResources(tx, trip, false)
		if err != nil {
			return err
		}
		// Preserve manual off-duty or maintenance changes, and never free resources used by another ongoing trip.
		var driverTrips, vehicleTrips int64
		if err := tx.Model(&models.Trip{}).Where("trip_id <> ? AND status = ? AND driver_id = ?", id, models.TripStatusOngoing, driverID).Count(&driverTrips).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.Trip{}).Where("trip_id <> ? AND status = ? AND vehicle_id = ?", id, models.TripStatusOngoing, trip.VehicleID).Count(&vehicleTrips).Error; err != nil {
			return err
		}
		if driverTrips == 0 && driver.Status == models.DriverStatusOnTrip {
			if err := tx.Model(&driver).Update("status", models.DriverStatusAvailable).Error; err != nil {
				return err
			}
		}
		if vehicleTrips == 0 && vehicle.Status == models.VehicleStatusOnTrip {
			if err := tx.Model(&vehicle).Update("status", models.VehicleStatusAvailable).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&trip).Update("status", models.TripStatusCompleted).Error; err != nil {
			return err
		}
		return tx.First(&trip, "trip_id = ?", id).Error
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, trip)
}
