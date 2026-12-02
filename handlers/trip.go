package handlers

import (
	"errors"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type tripCreateRequest struct {
	RouteID           int       `json:"route_id" binding:"required"`
	VehicleID         int       `json:"vehicle_id" binding:"required"`
	DriverID          int       `json:"driver_id" binding:"required"`
	DepartureDatetime time.Time `json:"departure_datetime" binding:"required"`
	TicketPrice       *float64  `json:"ticket_price"`
	DiscountPercent   *float64  `json:"discount_percent"`
}

type tripUpdateRequest struct {
	VehicleID         *int       `json:"vehicle_id"`
	DriverID          *int       `json:"driver_id"`
	DepartureDatetime *time.Time `json:"departure_datetime"`
	TicketPrice       *float64   `json:"ticket_price"`
	DiscountPercent   *float64   `json:"discount_percent"`
}

type SwaggerTripDetails struct {
	Trip     models.Trip    `json:"trip"`
	Route    routeView      `json:"route"`
	Stations []stationView  `json:"stations"`
	Vehicle  models.Vehicle `json:"vehicle"`
}

type tripSearchView struct {
	TripID            int       `gorm:"column:trip_id" json:"trip_id"`
	RouteID           int       `gorm:"column:route_id" json:"route_id"`
	OriginID          int       `gorm:"column:origin_id" json:"origin_id"`
	DestinationID     int       `gorm:"column:destination_id" json:"destination_id"`
	DepartureDatetime time.Time `gorm:"column:departure_datetime" json:"departure_datetime"`
	ArrivalDatetime   time.Time `gorm:"column:arrival_datetime" json:"arrival_datetime"`
	FinalPrice        float64   `gorm:"column:final_price" json:"final_price"`
	VehicleClass      string    `gorm:"column:vehicle_class" json:"vehicle_class"`
	AvailableSeats    int64     `gorm:"column:available_seats" json:"available_seats"`
}

type tripSeatView struct {
	TripSeatID int    `gorm:"column:trip_seat_id" json:"trip_seat_id"`
	SeatID     int    `gorm:"column:seat_id" json:"seat_id"`
	SeatNumber string `gorm:"column:seat_number" json:"seat_number"`
	SeatRow    int    `gorm:"column:seat_row" json:"seat_row"`
	SeatColumn int    `gorm:"column:seat_column" json:"seat_column"`
	Status     string `gorm:"column:status" json:"status"`
}

func tripError(c *gin.Context, err error) {
	var ae *authError
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &ae):
		pkg.Fail(c, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, gorm.ErrRecordNotFound):
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Trip or related record not found")
	case errors.Is(err, gorm.ErrForeignKeyViolated), errors.As(err, &pgErr) && pgErr.Code == "23503":
		pkg.Fail(c, http.StatusConflict, "RELATED_RECORD", "A related record is missing or in use")
	default:
		log.Printf("trip: %v", err)
		pkg.Fail(c, http.StatusInternalServerError, "DATABASE_ERROR", "Trip operation failed")
	}
}

func tripBadRequest(c *gin.Context, message string) {
	pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", message)
}

func tripID(c *gin.Context) (int, bool) {
	return routeParamID(c, "id")
}

func validTripID(id int) bool {
	return id > 0 && id <= maxDatabaseInt
}

func validTripMoney(value float64, maximum float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 &&
		value <= maximum && math.Abs(value*100-math.Round(value*100)) < 1e-7
}

// Date filters use the local calendar day in Cambodia, not the database server timezone.
func tripDay(value string) (time.Time, time.Time, error) {
	zone, err := time.LoadLocation("Asia/Phnom_Penh")
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	start, err := time.ParseInLocation("2006-01-02", value, zone)
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	return start, start.AddDate(0, 0, 1), nil
}

func tripQueryID(c *gin.Context, name string, required bool) (int, bool) {
	value := c.Query(name)
	if value == "" && !required {
		return 0, true
	}
	id, err := strconv.Atoi(value)
	if err != nil || !validTripID(id) {
		tripBadRequest(c, name+" must be a positive integer")
		return 0, false
	}
	return id, true
}

// SearchTrips counts seats that are free now, including expired holds.
// @Summary Search Trips
// @Description Access: Public.
// @Tags Trips
// @Produce json
// @Param origin_id query integer true "origin id"
// @Param destination_id query integer true "destination id"
// @Param date query string true "Date in YYYY-MM-DD, Cambodia time"
// @Param passengers query integer true "passengers"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]tripSearchView} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/search [get]
func SearchTrips(c *gin.Context) {
	origin, ok := tripQueryID(c, "origin_id", true)
	if !ok {
		return
	}
	destination, ok := tripQueryID(c, "destination_id", true)
	if !ok {
		return
	}
	passengers, ok := tripQueryID(c, "passengers", true)
	if !ok {
		return
	}
	if origin == destination || passengers > maxVehicleSeats {
		tripBadRequest(c, "Origin and destination must differ and passenger count must not exceed 10000")
		return
	}
	start, end, err := tripDay(c.Query("date"))
	if err != nil {
		tripBadRequest(c, "date must use YYYY-MM-DD")
		return
	}
	page, ok := staffPage(c)
	if !ok {
		return
	}
	now := time.Now()
	availableSQL := `SELECT trip_id, COUNT(*) AS available_seats FROM trip_seat
		WHERE (status = 'available' OR (status = 'held' AND hold_expires_at IS NOT NULL AND hold_expires_at <= ?))
		AND NOT EXISTS (` + activeBookingSeatSQL + `) GROUP BY trip_id`
	query := config.DB.WithContext(c.Request.Context()).Table("trip").
		Joins("JOIN route ON route.route_id = trip.route_id").
		Joins("JOIN vehicle ON vehicle.vehicle_id = trip.vehicle_id").
		Joins("JOIN ("+availableSQL+") AS available ON available.trip_id = trip.trip_id", now).
		Where("route.origin_id = ? AND route.destination_id = ? AND route.status = ?", origin, destination, models.RouteStatusActive).
		Where("trip.status = ? AND trip.departure_datetime >= ? AND trip.departure_datetime < ? AND trip.departure_datetime > ?",
			models.TripStatusScheduled, start, end, now).
		Where("available.available_seats >= ?", passengers)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		tripError(c, err)
		return
	}
	var trips []tripSearchView
	if err := query.Select("trip.trip_id, trip.route_id, route.origin_id, route.destination_id, trip.departure_datetime, trip.arrival_datetime, trip.final_price, vehicle.vehicle_class, available.available_seats").
		Order("trip.departure_datetime ASC, trip.trip_id ASC").Limit(page.Limit()).Offset(page.Offset()).Scan(&trips).Error; err != nil {
		tripError(c, err)
		return
	}
	if trips == nil {
		trips = []tripSearchView{}
	}
	pkg.OKWithMeta(c, trips, pkg.NewMeta(page, total))
}

// @Summary Get Trip By ID
// @Description Access: Public.
// @Tags Trips
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=SwaggerTripDetails} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id} [get]
func GetTripByID(c *gin.Context) {
	id, ok := tripID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	if err := db.First(&trip, "trip_id = ?", id).Error; err != nil {
		tripError(c, err)
		return
	}
	route, err := findRoute(db, trip.RouteID, false)
	if err != nil {
		tripError(c, err)
		return
	}
	stations, err := listRouteStations(db, trip.RouteID)
	if err != nil {
		tripError(c, err)
		return
	}
	var vehicle models.Vehicle
	if err := db.First(&vehicle, "vehicle_id = ?", trip.VehicleID).Error; err != nil {
		tripError(c, err)
		return
	}
	pkg.OK(c, gin.H{"trip": trip, "route": route, "stations": stations, "vehicle": vehicle})
}

// @Summary Get Trip Seats
// @Description Access: Public.
// @Tags Trips
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]tripSeatView} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id}/seats [get]
func GetTripSeats(c *gin.Context) {
	id, ok := tripID(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	if err := db.Select("trip_id").First(&trip, "trip_id = ?", id).Error; err != nil {
		tripError(c, err)
		return
	}
	var seats []tripSeatView
	now := time.Now()
	err := db.Table("trip_seat").
		Select(`trip_seat.trip_seat_id, seat.seat_id, seat.seat_number, seat.seat_row, seat.seat_column,
			CASE WHEN trip_seat.status = 'booked' THEN 'SOLD'
			WHEN EXISTS (`+activeBookingSeatSQL+`) THEN 'HELD'
			WHEN trip_seat.status = 'held' AND (trip_seat.hold_expires_at IS NULL OR trip_seat.hold_expires_at > ?) THEN 'HELD'
			WHEN trip_seat.status = 'available' OR (trip_seat.status = 'held' AND trip_seat.hold_expires_at <= ?) THEN 'AVAILABLE'
			ELSE 'INVALID' END AS status`, now, now).
		Joins("JOIN seat ON seat.seat_id = trip_seat.seat_id").
		Where("trip_seat.trip_id = ?", id).Order("seat.seat_row ASC, seat.seat_column ASC, seat.seat_id ASC").
		Scan(&seats).Error
	if err != nil {
		tripError(c, err)
		return
	}
	for _, seat := range seats {
		if seat.Status == "INVALID" {
			tripError(c, errors.New("trip contains an unknown seat status"))
			return
		}
	}
	if seats == nil {
		seats = []tripSeatView{}
	}
	pkg.OK(c, seats)
}

// @Summary Get All Trips
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Trips
// @Produce json
// @Param date query string false "Date in YYYY-MM-DD, Cambodia time"
// @Param route_id query integer false "route id"
// @Param vehicle_id query integer false "vehicle id"
// @Param driver_id query integer false "driver id"
// @Param status query string false "Status filter"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips [get]
func GetAllTrips(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	filters := []struct {
		name, column string
		id           int
	}{
		{name: "route_id", column: "route_id"}, {name: "vehicle_id", column: "vehicle_id"}, {name: "driver_id", column: "driver_id"},
	}
	for i := range filters {
		id, valid := tripQueryID(c, filters[i].name, false)
		if !valid {
			return
		}
		filters[i].id = id
	}
	status := strings.ToLower(strings.TrimSpace(c.Query("status")))
	switch status {
	case "", "scheduled", "boarding", "ongoing", "completed", "cancelled":
	default:
		tripBadRequest(c, "Invalid trip status")
		return
	}
	var start, end time.Time
	if value := c.Query("date"); value != "" {
		var err error
		start, end, err = tripDay(value)
		if err != nil {
			tripBadRequest(c, "date must use YYYY-MM-DD")
			return
		}
	}
	query := config.DB.WithContext(c.Request.Context()).Model(&models.Trip{})
	for _, filter := range filters {
		if filter.id > 0 {
			query = query.Where(filter.column+" = ?", filter.id)
		}
	}
	if status != "" {
		query = query.Where("status = ?", status)
	}
	if !start.IsZero() {
		query = query.Where("departure_datetime >= ? AND departure_datetime < ?", start, end)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		tripError(c, err)
		return
	}
	var trips []models.Trip
	if err := query.Order("departure_datetime DESC, trip_id DESC").Limit(page.Limit()).Offset(page.Offset()).Find(&trips).Error; err != nil {
		tripError(c, err)
		return
	}
	if trips == nil {
		trips = []models.Trip{}
	}
	pkg.OKWithMeta(c, trips, pkg.NewMeta(page, total))
}

// Lock resources in a fixed order so schedule checks and seat-layout changes serialize.
func lockTripResources(tx *gorm.DB, vehicleIDs, driverIDs []int, targetVehicle, targetDriver int) error {
	sort.Ints(vehicleIDs)
	sort.Ints(driverIDs)
	for i, id := range vehicleIDs {
		if i > 0 && id == vehicleIDs[i-1] {
			continue
		}
		var vehicle models.Vehicle
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&vehicle, "vehicle_id = ?", id).Error; err != nil {
			return err
		}
		if id == targetVehicle && vehicle.Status != models.VehicleStatusAvailable {
			return newAuthErr(http.StatusConflict, "VEHICLE_UNAVAILABLE", "Vehicle is not available")
		}
	}
	for i, id := range driverIDs {
		if i > 0 && id == driverIDs[i-1] {
			continue
		}
		var staff models.Staff
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", id).Error; err != nil {
			return err
		}
		var driver models.Driver
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&driver, "staff_id = ?", id).Error; err != nil {
			return err
		}
		if id == targetDriver {
			var role models.Role
			if err := tx.First(&role, "role_id = ?", staff.RoleID).Error; err != nil {
				return err
			}
			if staff.Status != models.AccountStatusActive || !strings.EqualFold(role.RoleName, "DRIVER") {
				return newAuthErr(http.StatusConflict, "DRIVER_UNAVAILABLE", "Driver account is not active")
			}
		}
	}
	return nil
}

func tripArrival(tx *gorm.DB, routeID int, departure time.Time) (time.Time, error) {
	var row struct {
		Arrival time.Time `gorm:"column:arrival"`
	}
	// Lock the route while using its duration so concurrent edits cannot alter this calculation.
	err := tx.Table("route").Select("CAST(? AS timestamptz) + estimated_duration AS arrival", departure).
		Clauses(clause.Locking{Strength: "SHARE"}).Where("route_id = ? AND status = ?", routeID, models.RouteStatusActive).
		Take(&row).Error
	if err != nil {
		return time.Time{}, err
	}
	if !row.Arrival.After(departure) {
		return time.Time{}, newAuthErr(http.StatusConflict, "INVALID_ROUTE_DURATION", "Route duration must be positive")
	}
	return row.Arrival, nil
}

func checkTripConflicts(tx *gorm.DB, tripID, vehicleID, driverID int, departure, arrival time.Time) error {
	var count int64
	err := tx.Model(&models.Trip{}).
		Where("trip_id <> ? AND status NOT IN ? AND (vehicle_id = ? OR driver_id = ?) AND departure_datetime < ? AND arrival_datetime > ?",
			tripID, []string{"cancelled", "completed"}, vehicleID, driverID, arrival, departure).
		Count(&count).Error
	if err != nil {
		return err
	}
	if count > 0 {
		return newAuthErr(http.StatusConflict, "SCHEDULE_CONFLICT", "Vehicle or driver already has an overlapping trip")
	}
	return nil
}

func createTripSeats(tx *gorm.DB, tripID, vehicleID int) error {
	var seats []models.Seat
	if err := tx.Where("vehicle_id = ?", vehicleID).Order("seat_id ASC").Find(&seats).Error; err != nil {
		return err
	}
	if len(seats) == 0 {
		return newAuthErr(http.StatusConflict, "NO_SEATS", "Vehicle has no seats")
	}
	tripSeats := make([]models.TripSeat, 0, len(seats))
	for _, seat := range seats {
		tripSeats = append(tripSeats, models.TripSeat{TripID: tripID, SeatID: seat.SeatID, Status: models.TripSeatStatusAvailable})
	}
	return tx.CreateInBatches(tripSeats, 500).Error
}

// @Summary Create Trip
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Trips
// @Produce json
// @Accept json
// @Param request body handlers.tripCreateRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips [post]
func CreateTrip(c *gin.Context) {
	var req tripCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil || !validTripID(req.RouteID) || !validTripID(req.VehicleID) || !validTripID(req.DriverID) ||
		req.TicketPrice == nil || !validTripMoney(*req.TicketPrice, 99999999.99) || !req.DepartureDatetime.After(time.Now()) ||
		(req.DiscountPercent != nil && !validTripMoney(*req.DiscountPercent, 100)) {
		tripBadRequest(c, "Invalid route, resources, future departure, price, or discount")
		return
	}
	discount := 0.0
	if req.DiscountPercent != nil {
		discount = *req.DiscountPercent
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	err := db.Transaction(func(tx *gorm.DB) error {
		arrival, err := tripArrival(tx, req.RouteID, req.DepartureDatetime)
		if err != nil {
			return err
		}
		if err := lockTripResources(tx, []int{req.VehicleID}, []int{req.DriverID}, req.VehicleID, req.DriverID); err != nil {
			return err
		}
		if !req.DepartureDatetime.After(time.Now()) {
			return newAuthErr(http.StatusConflict, "DEPARTURE_PASSED", "Trip departure must be in the future")
		}
		if err := checkTripConflicts(tx, 0, req.VehicleID, req.DriverID, req.DepartureDatetime, arrival); err != nil {
			return err
		}
		trip = models.Trip{RouteID: req.RouteID, VehicleID: req.VehicleID, DriverID: req.DriverID,
			DepartureDatetime: req.DepartureDatetime, ArrivalDatetime: arrival,
			TicketPrice: *req.TicketPrice, DiscountPercent: discount, Status: models.TripStatusScheduled}
		if err := tx.Create(&trip).Error; err != nil {
			return err
		}
		if err := createTripSeats(tx, trip.TripID, trip.VehicleID); err != nil {
			return err
		}
		return tx.First(&trip, "trip_id = ?", trip.TripID).Error
	})
	if err != nil {
		tripError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, trip)
}

// @Summary Update Trip
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Trips
// @Produce json
// @Accept json
// @Param request body handlers.tripUpdateRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id} [put]
func UpdateTrip(c *gin.Context) {
	id, ok := tripID(c)
	if !ok {
		return
	}
	var req tripUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil ||
		(req.VehicleID == nil && req.DriverID == nil && req.DepartureDatetime == nil && req.TicketPrice == nil && req.DiscountPercent == nil) ||
		(req.VehicleID != nil && !validTripID(*req.VehicleID)) || (req.DriverID != nil && !validTripID(*req.DriverID)) ||
		(req.TicketPrice != nil && !validTripMoney(*req.TicketPrice, 99999999.99)) ||
		(req.DiscountPercent != nil && !validTripMoney(*req.DiscountPercent, 100)) ||
		(req.DepartureDatetime != nil && !req.DepartureDatetime.After(time.Now())) {
		tripBadRequest(c, "Invalid trip update")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", id).Error; err != nil {
			return err
		}
		if trip.Status != models.TripStatusScheduled || !trip.DepartureDatetime.After(time.Now()) {
			return newAuthErr(http.StatusConflict, "TRIP_NOT_EDITABLE", "Only future scheduled trips can be edited")
		}
		vehicleID, driverID, departure := trip.VehicleID, trip.DriverID, trip.DepartureDatetime
		if req.VehicleID != nil {
			vehicleID = *req.VehicleID
		}
		if req.DriverID != nil {
			driverID = *req.DriverID
		}
		if req.DepartureDatetime != nil {
			departure = *req.DepartureDatetime
		}
		arrival := trip.ArrivalDatetime
		if req.DepartureDatetime != nil {
			var err error
			arrival, err = tripArrival(tx, trip.RouteID, departure)
			if err != nil {
				return err
			}
		}
		if err := lockTripResources(tx, []int{trip.VehicleID, vehicleID}, []int{trip.DriverID, driverID}, vehicleID, driverID); err != nil {
			return err
		}
		if !departure.After(time.Now()) {
			return newAuthErr(http.StatusConflict, "DEPARTURE_PASSED", "Trip departure must be in the future")
		}
		if err := checkTripConflicts(tx, id, vehicleID, driverID, departure, arrival); err != nil {
			return err
		}
		if vehicleID != trip.VehicleID {
			var count int64
			if err := tx.Model(&models.Booking{}).Where("trip_id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return newAuthErr(http.StatusConflict, "BOOKINGS_EXIST", "Cannot change the vehicle when bookings exist")
			}
			if err := tx.Model(&models.TripSeat{}).
				Where("trip_id = ? AND (status = ? OR (status = ? AND (hold_expires_at IS NULL OR hold_expires_at > ?)))",
					id, models.TripSeatStatusBooked, models.TripSeatStatusHeld, time.Now()).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return newAuthErr(http.StatusConflict, "SEATS_IN_USE", "Cannot change the vehicle while seats are booked or held")
			}
			if err := tx.Where("trip_id = ?", id).Delete(&models.TripSeat{}).Error; err != nil {
				return err
			}
			if err := createTripSeats(tx, id, vehicleID); err != nil {
				return err
			}
		}
		updates := map[string]any{"vehicle_id": vehicleID, "driver_id": driverID, "departure_datetime": departure, "arrival_datetime": arrival}
		if req.TicketPrice != nil {
			updates["ticket_price"] = *req.TicketPrice
		}
		if req.DiscountPercent != nil {
			updates["discount_percent"] = *req.DiscountPercent
		}
		if err := tx.Model(&trip).Updates(updates).Error; err != nil {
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

// CancelTrip refuses to simulate refunds or claim guest notifications were sent.
// @Summary Cancel Trip
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Trips
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerCancellationRequest false "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Trip} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/trips/{id}/cancel [patch]
func CancelTrip(c *gin.Context) {
	id, ok := tripID(c)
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
	if reason == "" {
		reason = "Trip cancelled by operator"
	}
	db := config.DB.WithContext(c.Request.Context())
	var trip models.Trip
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", id).Error; err != nil {
			return err
		}
		if trip.Status == models.TripStatusCancelled {
			return nil
		}
		if trip.Status != models.TripStatusScheduled && trip.Status != models.TripStatusBoarding {
			return newAuthErr(http.StatusConflict, "TRIP_NOT_CANCELLABLE", "Only scheduled or boarding trips can be cancelled")
		}
		var bookings []models.Booking
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("trip_id = ?", id).Find(&bookings).Error; err != nil {
			return err
		}
		bookingIDs := make([]int, 0, len(bookings))
		for _, booking := range bookings {
			bookingIDs = append(bookingIDs, booking.BookingID)
			switch booking.BookingStatus {
			case models.BookingStatusCompleted:
				return newAuthErr(http.StatusConflict, "BOOKING_COMPLETED", "Trip contains a completed booking")
			case models.BookingStatusPending, models.BookingStatusConfirmed, models.BookingStatusCancelled, models.BookingStatusExpired:
			default:
				return newAuthErr(http.StatusConflict, "BOOKING_STATUS_INVALID", "Trip contains a booking with an unknown status")
			}
			if (booking.BookingStatus == models.BookingStatusPending || booking.BookingStatus == models.BookingStatusConfirmed) && booking.PassengerID == nil {
				return newAuthErr(http.StatusConflict, "GUEST_NOTIFICATION_REQUIRED", "Guest notification integration is required before cancellation")
			}
		}
		if len(bookingIDs) > 0 {
			var payments []models.Payment
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("booking_id IN ?", bookingIDs).Find(&payments).Error; err != nil {
				return err
			}
			for _, payment := range payments {
				if payment.PaymentStatus != models.PaymentFailed && payment.PaymentStatus != models.PaymentRefunded {
					return newAuthErr(http.StatusConflict, "REFUND_INTEGRATION_REQUIRED", "A payment requires refund or payment-provider reconciliation")
				}
			}
		}
		now := time.Now()
		for _, booking := range bookings {
			if booking.BookingStatus != models.BookingStatusPending && booking.BookingStatus != models.BookingStatusConfirmed {
				continue
			}
			updates := map[string]any{"booking_status": models.BookingStatusCancelled, "cancelled_at": now, "cancel_reason": reason}
			if err := tx.Model(&models.Booking{}).Where("booking_id = ?", booking.BookingID).Updates(updates).Error; err != nil {
				return err
			}
			if err := tx.Model(&models.BookingSeat{}).Where("booking_id = ? AND is_active = ?", booking.BookingID, true).Update("is_active", false).Error; err != nil {
				return err
			}
			bookingID, tripID := booking.BookingID, id
			notification := models.Notification{PassengerID: booking.PassengerID, StaffID: booking.StaffID,
				BookingID: &bookingID, TripID: &tripID, Title: "Trip cancelled",
				Message: "Your trip was cancelled. Reason: " + reason}
			if err := tx.Create(&notification).Error; err != nil {
				return err
			}
		}
		if err := tx.Model(&trip).Update("status", models.TripStatusCancelled).Error; err != nil {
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
