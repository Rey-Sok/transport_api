package handlers

import (
	"errors"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const maxDatabaseInt = 2147483647

type locationRequest struct {
	Name      *string  `json:"name" binding:"omitempty,max=100"`
	NameKm    *string  `json:"name_km" binding:"omitempty,max=100"`
	Address   *string  `json:"address" binding:"omitempty,max=255"`
	Latitude  *float64 `json:"latitude"`
	Longitude *float64 `json:"longitude"`
}

type routeRequest struct {
	OriginID                 *int     `json:"origin_id"`
	DestinationID            *int     `json:"destination_id"`
	DistanceKm               *float64 `json:"distance_km"`
	EstimatedDurationMinutes *int     `json:"estimated_duration_minutes"`
}

type routeStopRequest struct {
	StopName             *string  `json:"stop_name" binding:"omitempty,max=100"`
	StopOrder            *int     `json:"stop_order"`
	ArrivalOffsetMinutes *int     `json:"arrival_offset_minutes"`
	Address              *string  `json:"address" binding:"omitempty,max=255"`
	Latitude             *float64 `json:"latitude"`
	Longitude            *float64 `json:"longitude"`
	GooglePlaceID        *string  `json:"google_place_id" binding:"omitempty,max=150"`
}

type routeView struct {
	RouteID                  int     `gorm:"column:route_id" json:"route_id"`
	OriginID                 int     `gorm:"column:origin_id" json:"origin_id"`
	DestinationID            int     `gorm:"column:destination_id" json:"destination_id"`
	DistanceKm               float64 `gorm:"column:distance_km" json:"distance_km"`
	EstimatedDurationMinutes float64 `gorm:"column:estimated_duration_minutes" json:"estimated_duration_minutes"`
	Status                   string  `gorm:"column:status" json:"status"`
}

type routeStopView struct {
	StopID               int      `gorm:"column:stop_id" json:"stop_id"`
	RouteID              int      `gorm:"column:route_id" json:"route_id"`
	StopName             string   `gorm:"column:stop_name" json:"stop_name"`
	StopOrder            int      `gorm:"column:stop_order" json:"stop_order"`
	ArrivalOffsetMinutes float64  `gorm:"column:arrival_offset_minutes" json:"arrival_offset_minutes"`
	Address              *string  `gorm:"column:address" json:"address,omitempty"`
	Latitude             *float64 `gorm:"column:latitude" json:"latitude,omitempty"`
	Longitude            *float64 `gorm:"column:longitude" json:"longitude,omitempty"`
	GooglePlaceID        *string  `gorm:"column:google_place_id" json:"google_place_id,omitempty"`
}

type SwaggerRouteDetails struct {
	Route routeView       `json:"route"`
	Stops []routeStopView `json:"stops"`
}

func routeError(c *gin.Context, err error) {
	var ae *authError
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &ae):
		pkg.Fail(c, ae.Status, ae.Code, ae.Message)
	case errors.Is(err, gorm.ErrRecordNotFound):
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Location, route, or stop not found")
	case errors.Is(err, gorm.ErrDuplicatedKey), errors.As(err, &pgErr) && pgErr.Code == "23505":
		pkg.Fail(c, http.StatusConflict, "ALREADY_EXISTS", "Location, route, or stop sequence already exists")
	case errors.Is(err, gorm.ErrForeignKeyViolated), errors.As(err, &pgErr) && pgErr.Code == "23503":
		pkg.Fail(c, http.StatusConflict, "IN_USE", "A related record is missing or still in use")
	default:
		log.Printf("location and route: %v", err)
		pkg.Fail(c, http.StatusInternalServerError, "DATABASE_ERROR", "Location or route operation failed")
	}
}

func routeBadRequest(c *gin.Context, message string) {
	pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", message)
}

func routeParamID(c *gin.Context, key string) (int, bool) {
	id, err := strconv.Atoi(c.Param(key))
	if err != nil || id < 1 || id > maxDatabaseInt {
		routeBadRequest(c, "ID must be a positive database integer")
		return 0, false
	}
	return id, true
}

func validCoordinate(value *float64, maximum float64) bool {
	return value == nil || (!math.IsNaN(*value) && !math.IsInf(*value, 0) && *value >= -maximum && *value <= maximum)
}

func locationUpdates(req locationRequest, create bool) (map[string]any, error) {
	if create && (req.Name == nil || req.Latitude == nil || req.Longitude == nil) {
		return nil, errors.New("name, latitude, and longitude are required")
	}
	if !validCoordinate(req.Latitude, 90) || !validCoordinate(req.Longitude, 180) {
		return nil, errors.New("Invalid latitude or longitude")
	}
	updates := map[string]any{}
	if req.Name != nil {
		name := strings.TrimSpace(*req.Name)
		if name == "" {
			return nil, errors.New("name cannot be empty")
		}
		updates["name"] = name
	}
	if req.NameKm != nil {
		updates["name_km"] = *req.NameKm
	}
	if req.Address != nil {
		updates["address"] = *req.Address
	}
	if req.Latitude != nil {
		updates["latitude"] = *req.Latitude
	}
	if req.Longitude != nil {
		updates["longitude"] = *req.Longitude
	}
	if len(updates) == 0 {
		return nil, errors.New("No fields to update")
	}
	return updates, nil
}

// @Summary Get All Locations
// @Description Access: Public.
// @Tags Locations
// @Produce json
// @Success 200 {object} pkg.Response{data=[]models.Location} "Success"
// @Router /api/v1/locations [get]
func GetAllLocations(c *gin.Context) {
	var locations []models.Location
	if err := config.DB.WithContext(c.Request.Context()).Order("name ASC, location_id ASC").Find(&locations).Error; err != nil {
		routeError(c, err)
		return
	}
	if locations == nil {
		locations = []models.Location{}
	}
	pkg.OK(c, locations)
}

// @Summary Create Location
// @Description Access: ADMIN.
// @Security BearerAuth
// @Description name, latitude, and longitude are required.
// @Tags Locations
// @Produce json
// @Accept json
// @Param request body handlers.locationRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.Location} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/locations [post]
func CreateLocation(c *gin.Context) {
	var req locationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid location")
		return
	}
	updates, err := locationUpdates(req, true)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	item := models.Location{Name: updates["name"].(string), NameKm: req.NameKm, Address: req.Address, Latitude: req.Latitude, Longitude: req.Longitude}
	if err := config.DB.WithContext(c.Request.Context()).Create(&item).Error; err != nil {
		routeError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, item)
}

// @Summary Update Location
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Locations
// @Produce json
// @Accept json
// @Param request body handlers.locationRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Location} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/locations/{id} [put]
func UpdateLocation(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req locationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid location")
		return
	}
	updates, err := locationUpdates(req, false)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var item models.Location
	err = db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&item, "location_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Model(&item).Updates(updates).Error; err != nil {
			return err
		}
		return tx.First(&item, "location_id = ?", id).Error
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, item)
}

// @Summary Delete Location
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Locations
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/locations/{id} [delete]
func DeleteLocation(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var location models.Location
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&location, "location_id = ?", id).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Route{}).Where("origin_id = ? OR destination_id = ?", id, id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "LOCATION_IN_USE", "Location is used by a route")
		}
		return tx.Delete(&location).Error
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Location deleted"})
}

func routeSelect(db *gorm.DB) *gorm.DB {
	return db.Table("route").Select("route.route_id, route.origin_id, route.destination_id, route.distance_km, route.status, (EXTRACT(EPOCH FROM route.estimated_duration) / 60.0)::double precision AS estimated_duration_minutes")
}

func findRoute(db *gorm.DB, id int, activeOnly bool) (routeView, error) {
	var route routeView
	query := routeSelect(db).Where("route.route_id = ?", id)
	if activeOnly {
		query = query.Where("route.status = ?", models.RouteStatusActive)
	}
	err := query.Take(&route).Error
	return route, err
}

func listRouteStops(db *gorm.DB, id int) ([]routeStopView, error) {
	var stops []routeStopView
	err := db.Table("route_stop").
		Select("stop_id, route_id, stop_name, stop_order, address, latitude, longitude, google_place_id, (EXTRACT(EPOCH FROM arrival_offset) / 60.0)::double precision AS arrival_offset_minutes").
		Where("route_id = ?", id).Order("stop_order ASC, stop_id ASC").Scan(&stops).Error
	if stops == nil {
		stops = []routeStopView{}
	}
	return stops, err
}

func findRouteStop(db *gorm.DB, routeID, stopID int) (routeStopView, error) {
	var stop routeStopView
	err := db.Table("route_stop").
		Select("stop_id, route_id, stop_name, stop_order, address, latitude, longitude, google_place_id, (EXTRACT(EPOCH FROM arrival_offset) / 60.0)::double precision AS arrival_offset_minutes").
		Where("route_id = ? AND stop_id = ?", routeID, stopID).Take(&stop).Error
	return stop, err
}

// GetAllRoutes exposes only active routes and supports location-ID or name filters.
// @Summary Get All Routes
// @Description Access: Public.
// @Tags Routes
// @Produce json
// @Param origin_id query integer false "origin id"
// @Param destination_id query integer false "destination id"
// @Param origin query string false "Origin name"
// @Param destination query string false "Destination name"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]routeView} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes [get]
func GetAllRoutes(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	filters := []struct {
		parameter, column string
		id                int
	}{
		{parameter: "origin_id", column: "route.origin_id"},
		{parameter: "destination_id", column: "route.destination_id"},
	}
	for i := range filters {
		if value := c.Query(filters[i].parameter); value != "" {
			id, err := strconv.Atoi(value)
			if err != nil || id < 1 || id > maxDatabaseInt {
				routeBadRequest(c, "Invalid origin or destination ID")
				return
			}
			filters[i].id = id
		}
	}
	query := routeSelect(config.DB.WithContext(c.Request.Context())).
		Joins("JOIN location AS origin ON origin.location_id = route.origin_id").
		Joins("JOIN location AS destination ON destination.location_id = route.destination_id").
		Where("route.status = ?", models.RouteStatusActive)
	for _, field := range filters {
		if field.id > 0 {
			query = query.Where(field.column+" = ?", field.id)
		}
	}
	if value := strings.TrimSpace(c.Query("origin")); value != "" {
		query = query.Where("(origin.name ILIKE ? OR origin.name_km ILIKE ?)", "%"+value+"%", "%"+value+"%")
	}
	if value := strings.TrimSpace(c.Query("destination")); value != "" {
		query = query.Where("(destination.name ILIKE ? OR destination.name_km ILIKE ?)", "%"+value+"%", "%"+value+"%")
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		routeError(c, err)
		return
	}
	var routes []routeView
	if err := query.Order("route.route_id ASC").Limit(page.Limit()).Offset(page.Offset()).Scan(&routes).Error; err != nil {
		routeError(c, err)
		return
	}
	if routes == nil {
		routes = []routeView{}
	}
	pkg.OKWithMeta(c, routes, pkg.NewMeta(page, total))
}

// @Summary Get Route By ID
// @Description Access: Public.
// @Tags Routes
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=SwaggerRouteDetails} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id} [get]
func GetRouteByID(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	route, err := findRoute(db, id, true)
	if err != nil {
		routeError(c, err)
		return
	}
	stops, err := listRouteStops(db, id)
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, gin.H{"route": route, "stops": stops})
}

func routeUpdates(req routeRequest, create bool) (map[string]any, error) {
	if create && (req.OriginID == nil || req.DestinationID == nil || req.DistanceKm == nil || req.EstimatedDurationMinutes == nil) {
		return nil, errors.New("origin_id, destination_id, distance_km, and estimated_duration_minutes are required")
	}
	updates := map[string]any{}
	if req.OriginID != nil {
		if *req.OriginID < 1 || *req.OriginID > maxDatabaseInt {
			return nil, errors.New("Invalid origin ID")
		}
		updates["origin_id"] = *req.OriginID
	}
	if req.DestinationID != nil {
		if *req.DestinationID < 1 || *req.DestinationID > maxDatabaseInt {
			return nil, errors.New("Invalid destination ID")
		}
		updates["destination_id"] = *req.DestinationID
	}
	if req.OriginID != nil && req.DestinationID != nil && *req.OriginID == *req.DestinationID {
		return nil, errors.New("Origin and destination must differ")
	}
	if req.DistanceKm != nil {
		d := *req.DistanceKm
		if math.IsNaN(d) || math.IsInf(d, 0) || d <= 0 || d > 99999.99 || math.Abs(d*100-math.Round(d*100)) > 1e-7 {
			return nil, errors.New("distance_km must be positive, at most 99999.99, with at most two decimal places")
		}
		updates["distance_km"] = d
	}
	if req.EstimatedDurationMinutes != nil {
		if *req.EstimatedDurationMinutes < 1 || *req.EstimatedDurationMinutes > maxDatabaseInt {
			return nil, errors.New("estimated_duration_minutes must be a positive integer")
		}
		updates["estimated_duration"] = fmt.Sprintf("%d minutes", *req.EstimatedDurationMinutes)
	}
	if len(updates) == 0 {
		return nil, errors.New("No fields to update")
	}
	return updates, nil
}

// @Summary Create Route
// @Description Access: ADMIN.
// @Security BearerAuth
// @Description origin_id, destination_id, distance_km, and estimated_duration_minutes are required.
// @Tags Routes
// @Produce json
// @Accept json
// @Param request body handlers.routeRequest true "Request body"
// @Success 201 {object} pkg.Response{data=routeView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes [post]
func CreateRoute(c *gin.Context) {
	var req routeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid route")
		return
	}
	updates, err := routeUpdates(req, true)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	item := models.Route{OriginID: *req.OriginID, DestinationID: *req.DestinationID, DistanceKm: *req.DistanceKm, EstimatedDuration: updates["estimated_duration"].(string), Status: models.RouteStatusActive}
	db := config.DB.WithContext(c.Request.Context())
	if err := db.Create(&item).Error; err != nil {
		routeError(c, err)
		return
	}
	view, err := findRoute(db, item.RouteID, false)
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, view)
}

// @Summary Update Route
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Routes
// @Produce json
// @Accept json
// @Param request body handlers.routeRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=routeView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id} [put]
func UpdateRoute(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req routeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid route")
		return
	}
	updates, err := routeUpdates(req, false)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var view routeView
	err = db.Transaction(func(tx *gorm.DB) error {
		// Select only IDs here to avoid decoding PostgreSQL intervals into strings.
		var current struct{ OriginID, DestinationID int }
		if err := tx.Table("route").Select("origin_id, destination_id").Clauses(clause.Locking{Strength: "UPDATE"}).Where("route_id = ?", id).Take(&current).Error; err != nil {
			return err
		}
		origin, destination := current.OriginID, current.DestinationID
		if req.OriginID != nil {
			origin = *req.OriginID
		}
		if req.DestinationID != nil {
			destination = *req.DestinationID
		}
		if origin == destination {
			return newAuthErr(http.StatusBadRequest, "INVALID_ROUTE", "Origin and destination must differ")
		}
		if err := tx.Model(&models.Route{}).Where("route_id = ?", id).Updates(updates).Error; err != nil {
			return err
		}
		var err error
		view, err = findRoute(tx, id, false)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, view)
}

// @Summary Update Route Status
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Routes
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerStatusRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=routeView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id}/status [patch]
func UpdateRouteStatus(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Status is required")
		return
	}
	status := strings.ToLower(strings.TrimSpace(req.Status))
	if status != "active" && status != "inactive" {
		routeBadRequest(c, "Status must be ACTIVE or INACTIVE")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var view routeView
	err := db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.Route{}).Where("route_id = ?", id).Update("status", status)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		var err error
		view, err = findRoute(tx, id, false)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, view)
}

// @Summary Get Route Stops
// @Description Access: Public.
// @Tags Route stops
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=[]routeStopView} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id}/stops [get]
func GetRouteStops(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	if _, err := findRoute(db, id, true); err != nil {
		routeError(c, err)
		return
	}
	stops, err := listRouteStops(db, id)
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, stops)
}

func stopUpdates(req routeStopRequest, create bool) (map[string]any, error) {
	if create && (req.StopName == nil || req.StopOrder == nil || req.ArrivalOffsetMinutes == nil) {
		return nil, errors.New("stop_name, stop_order, and arrival_offset_minutes are required")
	}
	if !validCoordinate(req.Latitude, 90) || !validCoordinate(req.Longitude, 180) {
		return nil, errors.New("Invalid latitude or longitude")
	}
	updates := map[string]any{}
	if req.StopName != nil {
		name := strings.TrimSpace(*req.StopName)
		if name == "" {
			return nil, errors.New("stop_name cannot be empty")
		}
		updates["stop_name"] = name
	}
	if req.StopOrder != nil {
		if *req.StopOrder < 1 || *req.StopOrder > maxDatabaseInt {
			return nil, errors.New("stop_order must be a positive integer")
		}
		updates["stop_order"] = *req.StopOrder
	}
	if req.ArrivalOffsetMinutes != nil {
		if *req.ArrivalOffsetMinutes < 0 || *req.ArrivalOffsetMinutes > maxDatabaseInt {
			return nil, errors.New("arrival_offset_minutes must be a non-negative integer")
		}
		updates["arrival_offset"] = fmt.Sprintf("%d minutes", *req.ArrivalOffsetMinutes)
	}
	if req.Address != nil {
		updates["address"] = *req.Address
	}
	if req.Latitude != nil {
		updates["latitude"] = *req.Latitude
	}
	if req.Longitude != nil {
		updates["longitude"] = *req.Longitude
	}
	if req.GooglePlaceID != nil {
		updates["google_place_id"] = *req.GooglePlaceID
	}
	if len(updates) == 0 {
		return nil, errors.New("No fields to update")
	}
	return updates, nil
}

// @Summary Create Route Stop
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Route stops
// @Produce json
// @Accept json
// @Param request body handlers.routeStopRequest true "Request body"
// @Param id path int true "id"
// @Success 201 {object} pkg.Response{data=routeStopView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id}/stops [post]
func CreateRouteStop(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req routeStopRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid stop")
		return
	}
	updates, err := stopUpdates(req, true)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	item := models.RouteStop{RouteID: id, StopName: updates["stop_name"].(string), StopOrder: *req.StopOrder,
		ArrivalOffset: updates["arrival_offset"].(string), Address: req.Address, Latitude: req.Latitude,
		Longitude: req.Longitude, GooglePlaceID: req.GooglePlaceID}
	db := config.DB.WithContext(c.Request.Context())
	var view routeStopView
	err = db.Transaction(func(tx *gorm.DB) error {
		if _, err := findRoute(tx, id, false); err != nil {
			return err
		}
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		var err error
		view, err = findRouteStop(tx, id, item.StopID)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, view)
}

// @Summary Update Route Stop
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Route stops
// @Produce json
// @Accept json
// @Param request body handlers.routeStopRequest true "Request body"
// @Param id path int true "id"
// @Param stopId path int true "stopId"
// @Success 200 {object} pkg.Response{data=routeStopView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id}/stops/{stopId} [put]
func UpdateRouteStop(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	stopID, ok := routeParamID(c, "stopId")
	if !ok {
		return
	}
	var req routeStopRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid stop")
		return
	}
	updates, err := stopUpdates(req, false)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var view routeStopView
	err = db.Transaction(func(tx *gorm.DB) error {
		result := tx.Model(&models.RouteStop{}).Where("route_id = ? AND stop_id = ?", id, stopID).Updates(updates)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		var err error
		view, err = findRouteStop(tx, id, stopID)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, view)
}

// The row lock prevents a booking from being inserted while the stop is deleted.
// @Summary Delete Route Stop
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Route stops
// @Produce json
// @Param id path int true "id"
// @Param stopId path int true "stopId"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/routes/{id}/stops/{stopId} [delete]
func DeleteRouteStop(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	stopID, ok := routeParamID(c, "stopId")
	if !ok {
		return
	}
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var stop struct{ StopID int }
		if err := tx.Table("route_stop").Select("stop_id").Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("route_id = ? AND stop_id = ?", id, stopID).Take(&stop).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Booking{}).Where("boarding_stop_id = ? OR dropoff_stop_id = ?", stopID, stopID).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "STOP_IN_USE", "Stop is used by a booking")
		}
		return tx.Where("route_id = ? AND stop_id = ?", id, stopID).Delete(&models.RouteStop{}).Error
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Stop deleted"})
}
