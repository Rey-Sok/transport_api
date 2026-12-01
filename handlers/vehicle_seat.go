package handlers

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxVehicleSeats = 10000

type vehicleTypeRequest struct {
	TypeName    *string `json:"type_name" binding:"omitempty,max=50"`
	Description *string `json:"description" binding:"omitempty,max=255"`
}

type vehicleRequest struct {
	VehicleTypeID *int      `json:"vehicle_type_id"`
	LicensePlate  *string   `json:"license_plate" binding:"omitempty,max=20"`
	VehicleClass  *string   `json:"vehicle_class"`
	SeatCapacity  *int      `json:"seat_capacity"`
	Facilities    *[]string `json:"facilities"`
	Image         *string   `json:"image" binding:"omitempty,max=255"`
}

type seatInput struct {
	SeatNumber string `json:"seat_number"`
	SeatRow    int    `json:"seat_row"`
	SeatColumn int    `json:"seat_column"`
}

type SwaggerSeatGenerateRequest struct {
	Rows    int `json:"rows" binding:"required"`
	Columns int `json:"columns" binding:"required"`
}

type SwaggerSeatLayoutRequest struct {
	Seats []seatInput `json:"seats"`
}

func vehicleIDParam(c *gin.Context, name string) (int, bool) {
	id, err := strconv.Atoi(c.Param(name))
	if err != nil || id <= 0 {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_ID", "ID must be a positive integer")
		return 0, false
	}
	return id, true
}

func vehicleBadRequest(c *gin.Context, message string) {
	pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", message)
}

func vehicleError(c *gin.Context, err error) {
	var ae *authError
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &ae):
		pkg.Fail(c, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, gorm.ErrRecordNotFound):
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Vehicle, type, or seat not found")
	case errors.Is(err, gorm.ErrDuplicatedKey), errors.As(err, &pgErr) && pgErr.Code == "23505":
		pkg.Fail(c, http.StatusConflict, "ALREADY_EXISTS", "Name, license plate, or seat already exists")
	case errors.Is(err, gorm.ErrForeignKeyViolated), errors.As(err, &pgErr) && pgErr.Code == "23503":
		pkg.Fail(c, http.StatusConflict, "IN_USE", "The record is referenced by other data or the vehicle type does not exist")
	default:
		log.Printf("vehicle: %v", err)
		pkg.Fail(c, http.StatusInternalServerError, "DATABASE_ERROR", "Vehicle operation failed")
	}
}

// @Summary Get All Vehicle Types
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Success 200 {object} pkg.Response{data=[]models.VehicleType} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Router /api/v1/vehicle-types [get]
func GetAllVehicleTypes(c *gin.Context) {
	var types []models.VehicleType
	if err := config.DB.WithContext(c.Request.Context()).Order("type_name ASC, vehicle_type_id ASC").Find(&types).Error; err != nil {
		vehicleError(c, err)
		return
	}
	if types == nil {
		types = []models.VehicleType{}
	}
	pkg.OK(c, types)
}

// @Summary Create Vehicle Type
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Accept json
// @Param request body handlers.vehicleTypeRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.VehicleType} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicle-types [post]
func CreateVehicleType(c *gin.Context) {
	var req vehicleTypeRequest
	if err := c.ShouldBindJSON(&req); err != nil || req.TypeName == nil || strings.TrimSpace(*req.TypeName) == "" {
		vehicleBadRequest(c, "A vehicle type name is required")
		return
	}
	item := models.VehicleType{TypeName: strings.TrimSpace(*req.TypeName), Description: req.Description}
	if err := config.DB.WithContext(c.Request.Context()).Create(&item).Error; err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, item)
}

// @Summary Update Vehicle Type
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Accept json
// @Param request body handlers.vehicleTypeRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.VehicleType} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicle-types/{id} [put]
func UpdateVehicleType(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var req vehicleTypeRequest
	if err := c.ShouldBindJSON(&req); err != nil || (req.TypeName == nil && req.Description == nil) {
		vehicleBadRequest(c, "Provide a valid name or description")
		return
	}
	updates := map[string]any{}
	if req.TypeName != nil {
		if strings.TrimSpace(*req.TypeName) == "" {
			vehicleBadRequest(c, "Name cannot be empty")
			return
		}
		updates["type_name"] = strings.TrimSpace(*req.TypeName)
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}
	db := config.DB.WithContext(c.Request.Context())
	var item models.VehicleType
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, "vehicle_type_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Model(&item).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&item, "vehicle_type_id = ?", id).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, item)
}

// @Summary Delete Vehicle Type
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicle-types/{id} [delete]
func DeleteVehicleType(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	err := db.Transaction(func(tx *gorm.DB) error {
		var item models.VehicleType
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, "vehicle_type_id = ?", id).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Vehicle{}).Where("vehicle_type_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "IN_USE", "Vehicle type is used by vehicles")
		}
		return tx.Delete(&item).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Vehicle type deleted"})
}

func vehicleClass(value string) (models.VehicleClass, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "normal":
		return models.VehicleClassNormal, true
	case "vip":
		return models.VehicleClassVIP, true
	default:
		return "", false
	}
}

func vehicleStatus(value string, allowOnTrip bool) (models.VehicleStatus, bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "available":
		return models.VehicleStatusAvailable, true
	case "maintenance":
		return models.VehicleStatusMaintenance, true
	case "retired":
		return models.VehicleStatusRetired, true
	case "on_trip":
		return models.VehicleStatusOnTrip, allowOnTrip
	default:
		return "", false
	}
}

// @Summary Get All Vehicles
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Param status query string false "Status filter"
// @Param class query string false "Vehicle class"
// @Param vehicle_type_id query integer false "vehicle type id"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Vehicle} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles [get]
func GetAllVehicles(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	query := config.DB.WithContext(c.Request.Context()).Model(&models.Vehicle{})
	if value := c.Query("status"); value != "" {
		status, valid := vehicleStatus(value, true)
		if !valid {
			vehicleBadRequest(c, "Invalid vehicle status")
			return
		}
		query = query.Where("status = ?", status)
	}
	if value := c.Query("class"); value != "" {
		class, valid := vehicleClass(value)
		if !valid {
			vehicleBadRequest(c, "Invalid vehicle class")
			return
		}
		query = query.Where("vehicle_class = ?", class)
	}
	if value := c.Query("vehicle_type_id"); value != "" {
		id, err := strconv.Atoi(value)
		if err != nil || id <= 0 {
			vehicleBadRequest(c, "Invalid vehicle type ID")
			return
		}
		query = query.Where("vehicle_type_id = ?", id)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		vehicleError(c, err)
		return
	}
	var vehicles []models.Vehicle
	if err := query.Order("vehicle_id DESC").Limit(page.Limit()).Offset(page.Offset()).Find(&vehicles).Error; err != nil {
		vehicleError(c, err)
		return
	}
	if vehicles == nil {
		vehicles = []models.Vehicle{}
	}
	pkg.OKWithMeta(c, vehicles, pkg.NewMeta(page, total))
}

// @Summary Get Vehicle By ID
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Vehicle} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id} [get]
func GetVehicleByID(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var vehicle models.Vehicle
	if err := config.DB.WithContext(c.Request.Context()).First(&vehicle, "vehicle_id = ?", id).Error; err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, vehicle)
}

func vehicleUpdates(req vehicleRequest, create bool) (map[string]any, error) {
	updates := map[string]any{}
	if create && (req.VehicleTypeID == nil || req.LicensePlate == nil || req.SeatCapacity == nil) {
		return nil, errors.New("vehicle_type_id, license_plate, and seat_capacity are required")
	}
	if req.VehicleTypeID != nil {
		if *req.VehicleTypeID <= 0 {
			return nil, errors.New("vehicle_type_id must be positive")
		}
		updates["vehicle_type_id"] = *req.VehicleTypeID
	}
	if req.LicensePlate != nil {
		plate := strings.TrimSpace(*req.LicensePlate)
		if plate == "" {
			return nil, errors.New("license_plate cannot be empty")
		}
		updates["license_plate"] = plate
	}
	if req.VehicleClass != nil {
		class, ok := vehicleClass(*req.VehicleClass)
		if !ok {
			return nil, errors.New("vehicle_class must be NORMAL or VIP")
		}
		updates["vehicle_class"] = class
	}
	if req.SeatCapacity != nil {
		if *req.SeatCapacity < 1 || *req.SeatCapacity > maxVehicleSeats {
			return nil, errors.New("seat_capacity must be between 1 and 10000")
		}
		updates["seat_capacity"] = *req.SeatCapacity
	}
	if req.Facilities != nil {
		for _, facility := range *req.Facilities {
			if strings.TrimSpace(facility) == "" {
				return nil, errors.New("facilities cannot contain empty values")
			}
		}
		data, err := json.Marshal(*req.Facilities)
		if err != nil {
			return nil, err
		}
		updates["facilities"] = models.JSONB(data)
	}
	if req.Image != nil {
		updates["image"] = *req.Image
	}
	if !create && len(updates) == 0 {
		return nil, errors.New("No fields to update")
	}
	return updates, nil
}

// @Summary Create Vehicle
// @Description Access: ADMIN.
// @Security BearerAuth
// @Description vehicle_type_id, license_plate, and seat_capacity are required. Seats are created separately.
// @Tags Vehicles
// @Produce json
// @Accept json
// @Param request body handlers.vehicleRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.Vehicle} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles [post]
func CreateVehicle(c *gin.Context) {
	var req vehicleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		vehicleBadRequest(c, "Invalid vehicle information")
		return
	}
	updates, err := vehicleUpdates(req, true)
	if err != nil {
		vehicleBadRequest(c, err.Error())
		return
	}
	item := models.Vehicle{
		VehicleTypeID: updates["vehicle_type_id"].(int), LicensePlate: updates["license_plate"].(string),
		SeatCapacity: updates["seat_capacity"].(int), VehicleClass: models.VehicleClassNormal,
		Status: models.VehicleStatusAvailable, Facilities: models.JSONB("[]"), Image: req.Image,
	}
	if class, ok := updates["vehicle_class"].(models.VehicleClass); ok {
		item.VehicleClass = class
	}
	if facilities, ok := updates["facilities"].(models.JSONB); ok {
		item.Facilities = facilities
	}
	if err := config.DB.WithContext(c.Request.Context()).Create(&item).Error; err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, item)
}

// @Summary Update Vehicle
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicles
// @Produce json
// @Accept json
// @Param request body handlers.vehicleRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Vehicle} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id} [put]
func UpdateVehicle(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var req vehicleRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		vehicleBadRequest(c, "Invalid vehicle information")
		return
	}
	updates, err := vehicleUpdates(req, false)
	if err != nil {
		vehicleBadRequest(c, err.Error())
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var item models.Vehicle
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, "vehicle_id = ?", id).Error; err != nil {
			return err
		}
		if req.SeatCapacity != nil {
			var count int64
			if err := tx.Model(&models.Seat{}).Where("vehicle_id = ?", id).Count(&count).Error; err != nil {
				return err
			}
			if count > int64(*req.SeatCapacity) {
				return newAuthErr(http.StatusConflict, "CAPACITY_EXCEEDED", "Capacity cannot be lower than the current seat count")
			}
		}
		if err := tx.Model(&item).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&item, "vehicle_id = ?", id).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, item)
}

// @Summary Update Vehicle Status
// @Description Access: ADMIN.
// @Security BearerAuth
// @Description Status must be AVAILABLE, MAINTENANCE, or RETIRED.
// @Tags Vehicles
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerStatusRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Vehicle} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id}/status [patch]
func UpdateVehicleStatus(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		vehicleBadRequest(c, "Status is required")
		return
	}
	status, valid := vehicleStatus(req.Status, false)
	if !valid {
		vehicleBadRequest(c, "Status must be AVAILABLE, MAINTENANCE, or RETIRED")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var item models.Vehicle
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, "vehicle_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Model(&item).Update("status", status).Error; err != nil {
			return err
		}
		return tx.First(&item, "vehicle_id = ?", id).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, item)
}

// @Summary Get Vehicle Seats
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Vehicle seats
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]models.Seat} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id}/seats [get]
func GetVehicleSeats(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var vehicle models.Vehicle
	if err := db.First(&vehicle, "vehicle_id = ?", id).Error; err != nil {
		vehicleError(c, err)
		return
	}
	seats, err := listVehicleSeats(db, id)
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, seats)
}

func listVehicleSeats(db *gorm.DB, id int) ([]models.Seat, error) {
	var seats []models.Seat
	err := db.Where("vehicle_id = ?", id).Order("seat_row ASC, seat_column ASC, seat_id ASC").Find(&seats).Error
	if seats == nil {
		seats = []models.Seat{}
	}
	return seats, err
}

// Locking the vehicle also blocks concurrent trip inserts that reference it.
func lockSeatLayout(tx *gorm.DB, id int) (models.Vehicle, error) {
	var vehicle models.Vehicle
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&vehicle, "vehicle_id = ?", id).Error; err != nil {
		return vehicle, err
	}
	var count int64
	err := tx.Model(&models.Trip{}).
		Where("vehicle_id = ? AND status NOT IN ? AND (departure_datetime > ? OR status IN ?)",
			id, []string{"completed", "cancelled"}, time.Now(), []string{"boarding", "ongoing"}).
		Count(&count).Error
	if err != nil {
		return vehicle, err
	}
	if count > 0 {
		return vehicle, newAuthErr(http.StatusConflict, "TRIPS_EXIST", "Cannot change seats while upcoming or active trips exist")
	}
	return vehicle, nil
}

func seatColumnName(column int) string {
	var result string
	for column > 0 {
		column--
		result = string(rune('A'+column%26)) + result
		column /= 26
	}
	return result
}

// @Summary Generate Vehicle Seats
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicle seats
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerSeatGenerateRequest true "Request body"
// @Param id path int true "id"
// @Success 201 {object} pkg.Response{data=[]models.Seat} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id}/seats/generate [post]
func GenerateVehicleSeats(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Rows    int `json:"rows" binding:"required,min=1,max=10000"`
		Columns int `json:"columns" binding:"required,min=1,max=10000"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Rows > maxVehicleSeats/req.Columns {
		vehicleBadRequest(c, "Rows and columns must be positive and produce at most 10000 seats")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var seats []models.Seat
	err := db.Transaction(func(tx *gorm.DB) error {
		vehicle, err := lockSeatLayout(tx, id)
		if err != nil {
			return err
		}
		if req.Rows*req.Columns > vehicle.SeatCapacity {
			return newAuthErr(http.StatusConflict, "CAPACITY_EXCEEDED", "Layout exceeds vehicle capacity")
		}
		var count int64
		if err := tx.Model(&models.Seat{}).Where("vehicle_id = ?", id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "SEATS_EXIST", "Generate requires an empty seat layout")
		}
		seats = make([]models.Seat, 0, req.Rows*req.Columns)
		for row := 1; row <= req.Rows; row++ {
			for column := 1; column <= req.Columns; column++ {
				seats = append(seats, models.Seat{VehicleID: id, SeatNumber: fmt.Sprintf("%d%s", row, seatColumnName(column)), SeatRow: row, SeatColumn: column})
			}
		}
		return tx.CreateInBatches(seats, 500).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, seats)
}

func validateSeats(input []seatInput) error {
	if len(input) > maxVehicleSeats {
		return errors.New("Layout cannot exceed 10000 seats")
	}
	numbers := make(map[string]bool, len(input))
	positions := make(map[[2]int]bool, len(input))
	for _, seat := range input {
		if strings.TrimSpace(seat.SeatNumber) != seat.SeatNumber || seat.SeatNumber == "" ||
			utf8.RuneCountInString(seat.SeatNumber) > 10 || seat.SeatRow <= 0 || seat.SeatColumn <= 0 ||
			int64(seat.SeatRow) > 2147483647 || int64(seat.SeatColumn) > 2147483647 {
			return errors.New("Each seat needs a valid number (up to 10 characters), positive row, and positive column")
		}
		position := [2]int{seat.SeatRow, seat.SeatColumn}
		if numbers[seat.SeatNumber] || positions[position] {
			return errors.New("Seat numbers and positions must be unique")
		}
		numbers[seat.SeatNumber], positions[position] = true, true
	}
	return nil
}

// ReplaceVehicleSeats keeps identical seats, preserving their IDs and trip history.
// @Summary Replace Vehicle Seats
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicle seats
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerSeatLayoutRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]models.Seat} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id}/seats [put]
func ReplaceVehicleSeats(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	var req struct {
		Seats *[]seatInput `json:"seats"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || req.Seats == nil {
		vehicleBadRequest(c, "seats must be an array")
		return
	}
	if err := validateSeats(*req.Seats); err != nil {
		vehicleBadRequest(c, err.Error())
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var result []models.Seat
	err := db.Transaction(func(tx *gorm.DB) error {
		vehicle, err := lockSeatLayout(tx, id)
		if err != nil {
			return err
		}
		if len(*req.Seats) > vehicle.SeatCapacity {
			return newAuthErr(http.StatusConflict, "CAPACITY_EXCEEDED", "Layout exceeds vehicle capacity")
		}
		oldSeats, err := listVehicleSeats(tx, id)
		if err != nil {
			return err
		}
		desired := make(map[seatInput]bool, len(*req.Seats))
		for _, seat := range *req.Seats {
			desired[seat] = true
		}
		existing := make(map[seatInput]bool, len(oldSeats))
		var remove []int
		for _, seat := range oldSeats {
			key := seatInput{SeatNumber: seat.SeatNumber, SeatRow: seat.SeatRow, SeatColumn: seat.SeatColumn}
			existing[key] = true
			if !desired[key] {
				remove = append(remove, seat.SeatID)
			}
		}
		if len(remove) > 0 {
			var count int64
			if err := tx.Model(&models.TripSeat{}).Where("seat_id IN ?", remove).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return newAuthErr(http.StatusConflict, "SEAT_IN_USE", "Cannot remove or change a seat referenced by trip history")
			}
			if err := tx.Where("vehicle_id = ? AND seat_id IN ?", id, remove).Delete(&models.Seat{}).Error; err != nil {
				return err
			}
		}
		var add []models.Seat
		for _, seat := range *req.Seats {
			if !existing[seat] {
				add = append(add, models.Seat{VehicleID: id, SeatNumber: seat.SeatNumber, SeatRow: seat.SeatRow, SeatColumn: seat.SeatColumn})
			}
		}
		if len(add) > 0 {
			if err := tx.CreateInBatches(add, 500).Error; err != nil {
				return err
			}
		}
		result, err = listVehicleSeats(tx, id)
		return err
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, result)
}

// @Summary Delete Vehicle Seat
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Vehicle seats
// @Produce json
// @Param id path int true "id"
// @Param seatId path int true "seatId"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/vehicles/{id}/seats/{seatId} [delete]
func DeleteVehicleSeat(c *gin.Context) {
	id, ok := vehicleIDParam(c, "id")
	if !ok {
		return
	}
	seatID, ok := vehicleIDParam(c, "seatId")
	if !ok {
		return
	}
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if _, err := lockSeatLayout(tx, id); err != nil {
			return err
		}
		var seat models.Seat
		if err := tx.First(&seat, "vehicle_id = ? AND seat_id = ?", id, seatID).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.TripSeat{}).Where("seat_id = ?", seatID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "SEAT_IN_USE", "Cannot delete a seat referenced by trip history")
		}
		return tx.Delete(&seat).Error
	})
	if err != nil {
		vehicleError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Seat deleted"})
}
