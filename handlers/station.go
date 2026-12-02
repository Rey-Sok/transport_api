package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type stationRequest struct {
	LocationID           *int     `json:"location_id"`
	StopName             *string  `json:"stop_name" binding:"omitempty,max=100"`
	Address              *string  `json:"address" binding:"omitempty,max=255"`
	Latitude             *float64 `json:"latitude"`
	Longitude            *float64 `json:"longitude"`
	GooglePlaceID        *string  `json:"google_place_id" binding:"omitempty,max=150"`
	RouteID              *int     `json:"route_id"`
	StopOrder            *int     `json:"stop_order"`
	ArrivalOffsetMinutes *int     `json:"arrival_offset_minutes"`
	ClearRoute           bool     `json:"clear_route"`
}

type stationView struct {
	StationID            int      `gorm:"column:station_id" json:"station_id"`
	LocationID           int      `gorm:"column:location_id" json:"location_id"`
	StopName             string   `gorm:"column:stop_name" json:"stop_name"`
	Address              *string  `gorm:"column:address" json:"address,omitempty"`
	Latitude             *float64 `gorm:"column:latitude" json:"latitude,omitempty"`
	Longitude            *float64 `gorm:"column:longitude" json:"longitude,omitempty"`
	GooglePlaceID        *string  `gorm:"column:google_place_id" json:"google_place_id,omitempty"`
	RouteID              *int     `gorm:"column:route_id" json:"route_id"`
	StopOrder            *int     `gorm:"column:stop_order" json:"stop_order"`
	ArrivalOffsetMinutes *float64 `gorm:"column:arrival_offset_minutes" json:"arrival_offset_minutes"`
}

func stationSelect(db *gorm.DB) *gorm.DB {
	return db.Table("station").Select(`station_id, location_id, stop_name, address, latitude, longitude, google_place_id,
		route_id, stop_order, (EXTRACT(EPOCH FROM arrival_offset) / 60.0)::double precision AS arrival_offset_minutes`)
}

func listRouteStations(db *gorm.DB, id int) ([]stationView, error) {
	stations := []stationView{}
	err := stationSelect(db).Where("route_id = ?", id).Order("stop_order ASC, station_id ASC").Scan(&stations).Error
	return stations, err
}

func findStation(db *gorm.DB, id int) (stationView, error) {
	var station stationView
	err := stationSelect(db).Where("station_id = ?", id).Take(&station).Error
	return station, err
}

func stationUpdates(req stationRequest, create bool) (map[string]any, error) {
	if create && (req.LocationID == nil || req.StopName == nil) {
		return nil, errors.New("location_id and stop_name are required")
	}
	if !validCoordinate(req.Latitude, 90) || !validCoordinate(req.Longitude, 180) {
		return nil, errors.New("Invalid latitude or longitude")
	}
	updates := make(map[string]any)
	if (req.RouteID == nil) != (req.StopOrder == nil) {
		return nil, errors.New("route_id and stop_order must be provided together")
	}
	if req.ClearRoute && (create || req.RouteID != nil || req.ArrivalOffsetMinutes != nil) {
		return nil, errors.New("clear_route cannot be combined with route or arrival offset")
	}
	if req.RouteID != nil {
		if *req.RouteID < 1 || *req.RouteID > maxDatabaseInt || *req.StopOrder < 1 || *req.StopOrder > maxDatabaseInt {
			return nil, errors.New("route_id and stop_order must be positive integers")
		}
		updates["route_id"] = *req.RouteID
		updates["stop_order"] = *req.StopOrder
	}
	if req.ClearRoute {
		updates["route_id"], updates["stop_order"], updates["arrival_offset"] = nil, nil, nil
	}
	if req.ArrivalOffsetMinutes != nil {
		if *req.ArrivalOffsetMinutes < 0 || *req.ArrivalOffsetMinutes > maxDatabaseInt || (create && req.RouteID == nil) {
			return nil, errors.New("arrival_offset_minutes requires a route and must be non-negative")
		}
		updates["arrival_offset"] = fmt.Sprintf("%d minutes", *req.ArrivalOffsetMinutes)
	}
	if req.LocationID != nil {
		if *req.LocationID <= 0 || *req.LocationID > maxDatabaseInt {
			return nil, errors.New("Invalid location ID")
		}
		updates["location_id"] = *req.LocationID
	}
	if req.StopName != nil {
		name := strings.TrimSpace(*req.StopName)
		if name == "" {
			return nil, errors.New("stop_name cannot be empty")
		}
		updates["stop_name"] = name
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

// GetStations lists stations, optionally filtered by location and route.
// @Summary List stations
// @Tags Stations
// @Produce json
// @Param location_id query int false "Location ID"
// @Param route_id query int false "Route ID"
// @Success 200 {object} pkg.Response{data=[]stationView}
// @Router /api/v1/stations [get]
func GetStations(c *gin.Context) {
	query := stationSelect(config.DB.WithContext(c.Request.Context()))
	if c.Query("location_id") != "" {
		id, ok := tripQueryID(c, "location_id", true)
		if !ok {
			return
		}
		query = query.Where("location_id = ?", id)
	}
	if c.Query("route_id") != "" {
		id, ok := tripQueryID(c, "route_id", true)
		if !ok {
			return
		}
		query = query.Where("route_id = ?", id)
	}
	var stations []stationView
	if err := query.Order("stop_name ASC, station_id ASC").Scan(&stations).Error; err != nil {
		routeError(c, err)
		return
	}
	if stations == nil {
		stations = []stationView{}
	}
	pkg.OK(c, stations)
}

// @Summary List stations on a route
// @Tags Stations
// @Produce json
// @Param id path int true "Route ID"
// @Success 200 {object} pkg.Response{data=[]stationView}
// @Router /api/v1/routes/{id}/stations [get]
func GetRouteStations(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	if _, err := findRoute(db, id, true); err != nil {
		routeError(c, err)
		return
	}
	stations, err := listRouteStations(db, id)
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, stations)
}

// CreateStation adds a station to one location and optionally one route.
// @Summary Create station
// @Description location_id and stop_name are required. route_id and stop_order must be provided together; arrival_offset_minutes is optional.
// @Security BearerAuth
// @Tags Stations
// @Accept json
// @Produce json
// @Param request body handlers.stationRequest true "Station"
// @Success 201 {object} pkg.Response{data=stationView}
// @Router /api/v1/stations [post]
func CreateStation(c *gin.Context) {
	var req stationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid station")
		return
	}
	updates, err := stationUpdates(req, true)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	item := models.Station{LocationID: *req.LocationID, StopName: updates["stop_name"].(string),
		Address: req.Address, Latitude: req.Latitude, Longitude: req.Longitude, GooglePlaceID: req.GooglePlaceID,
		RouteID: req.RouteID, StopOrder: req.StopOrder}
	if offset, ok := updates["arrival_offset"].(string); ok {
		item.ArrivalOffset = &offset
	}
	var view stationView
	err = config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&item).Error; err != nil {
			return err
		}
		var err error
		view, err = findStation(tx, item.StationID)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, view)
}

// UpdateStation updates station details and route assignment.
// @Summary Update station
// @Description Provide route_id and stop_order together, or clear_route=true to detach an unbooked station. Changing route clears the old offset unless a new one is provided.
// @Security BearerAuth
// @Tags Stations
// @Accept json
// @Produce json
// @Param id path int true "Station ID"
// @Param request body handlers.stationRequest true "Station fields"
// @Success 200 {object} pkg.Response{data=stationView}
// @Router /api/v1/stations/{id} [put]
func UpdateStation(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	var req stationRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		routeBadRequest(c, "Invalid station")
		return
	}
	updates, err := stationUpdates(req, false)
	if err != nil {
		routeBadRequest(c, err.Error())
		return
	}
	var station models.Station
	var view stationView
	err = config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Select("station_id", "location_id", "route_id", "stop_order").Clauses(clause.Locking{Strength: "UPDATE"}).First(&station, "station_id = ?", id).Error; err != nil {
			return err
		}
		if req.ArrivalOffsetMinutes != nil && req.RouteID == nil && station.RouteID == nil {
			return newAuthErr(http.StatusBadRequest, "INVALID_REQUEST", "arrival_offset_minutes requires a route")
		}
		if req.RouteID != nil && (station.RouteID == nil || *req.RouteID != *station.RouteID) && req.ArrivalOffsetMinutes == nil {
			updates["arrival_offset"] = nil
		}
		assignmentChanged := req.ClearRoute && station.RouteID != nil ||
			req.RouteID != nil && (station.RouteID == nil || *req.RouteID != *station.RouteID || station.StopOrder == nil || *req.StopOrder != *station.StopOrder) ||
			req.LocationID != nil && *req.LocationID != station.LocationID
		if assignmentChanged {
			var count int64
			if err := tx.Model(&models.Booking{}).Where("boarding_stop_id = ? OR dropoff_stop_id = ?", id, id).Count(&count).Error; err != nil {
				return err
			}
			if count > 0 {
				return newAuthErr(http.StatusConflict, "STATION_IN_USE", "Cannot change the location, route or order of a booked station")
			}
		}
		if err := tx.Model(&station).Updates(updates).Error; err != nil {
			return err
		}
		var err error
		view, err = findStation(tx, id)
		return err
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, view)
}

// DeleteStation rejects stations referenced by bookings.
// @Summary Delete station
// @Security BearerAuth
// @Tags Stations
// @Produce json
// @Param id path int true "Station ID"
// @Success 200 {object} pkg.Response
// @Router /api/v1/stations/{id} [delete]
func DeleteStation(c *gin.Context) {
	id, ok := routeParamID(c, "id")
	if !ok {
		return
	}
	err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var station models.Station
		if err := tx.Select("station_id").Clauses(clause.Locking{Strength: "UPDATE"}).First(&station, "station_id = ?", id).Error; err != nil {
			return err
		}
		var count int64
		if err := tx.Model(&models.Booking{}).Where("boarding_stop_id = ? OR dropoff_stop_id = ?", id, id).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return newAuthErr(http.StatusConflict, "STATION_IN_USE", "Station is used by a booking")
		}
		return tx.Delete(&station).Error
	})
	if err != nil {
		routeError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Station deleted"})
}
