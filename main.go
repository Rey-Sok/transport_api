package main

import (
	"log"
	"os"
	"transport_api/config"
	"transport_api/middleware"
	"transport_api/routes"

	"github.com/gin-gonic/gin"
)

// @title Transport API
// @version 1.0
// @description REST API for transport management, including authentication, routes, vehicles, trips, and bookings.
// @description
// @description Use the Authorize button to enter an access token and try protected endpoints.
// @BasePath /
// @tag.name Authentication
// @tag.description Passenger and staff sign-in, profiles, tokens, and password recovery.
// @tag.name Bookings
// @tag.description Create and manage passenger bookings, seat holds, and check-ins.
// @tag.name Drivers
// @tag.description Browse staff drivers and their trip history.
// @tag.name Driver trips
// @tag.description View and update trips assigned to the authenticated driver.
// @tag.name Health
// @tag.description Service availability check.
// @tag.name Locations
// @tag.description Browse and manage transport locations.
// @tag.name Payments
// @tag.description ABA KHQR payments and supported payment methods.
// @tag.name Passengers
// @tag.description Administer passenger accounts.
// @tag.name Roles and permissions
// @tag.description View roles and manage role permission assignments.
// @tag.name Routes
// @tag.description Browse and manage transport routes.
// @tag.name Staff
// @tag.description Administer staff accounts and status.
// @tag.name Stations
// @tag.description Manage stations belonging to locations and optionally routes.
// @tag.name Trips
// @tag.description Search, view, and manage scheduled trips.
// @tag.name Vehicles
// @tag.description Browse and manage vehicles and vehicle types.
// @tag.name Vehicle seats
// @tag.description View and manage vehicle seat layouts.
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Paste your access token, with or without the Bearer prefix.
func main() {
	// connections database
	config.ConnectDatabase()

	// register route
	r := gin.Default()

	// register cors
	r.Use(middleware.CORSMiddleware())

	routes.SetupRoutes(r)

	// Get server port
	port := os.Getenv("PORT")
	if port == "" {
		port = os.Getenv("SERVER_PORT")
	}
	if port == "" {
		port = "8080"
	}

	// Display server URL
	log.Println("Server running on: " + port)

	// Start server
	if err := r.Run("0.0.0.0:" + port); err != nil {
		log.Fatal(err)
	}
}
