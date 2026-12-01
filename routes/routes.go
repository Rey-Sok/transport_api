package routes

import (
	"log"
	"transport_api/config"
	_ "transport_api/docs"
	"transport_api/handlers"
	"transport_api/middleware"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

func registerSwagger(route *gin.Engine) {
	route.GET("/swagger/*any", ginSwagger.WrapHandler(
		swaggerFiles.Handler,
		ginSwagger.DocExpansion("none"),
		ginSwagger.DefaultModelsExpandDepth(-1),
	))
}

func SetupRoutes(route *gin.Engine) {

	// Initialize the password-reset mailer.
	mailer, err := handlers.NewResendMailerFromEnv()
	if err != nil {
		log.Fatalf("Authentication configuration: %v", err)
	}

	// Initialize authentication handler.
	auth, err := handlers.NewAuthHandler(config.DB, mailer)
	if err != nil {
		log.Fatalf("Authentication configuration: %v", err)
	}

	// Health check.
	route.GET("/", handlers.Health)
	registerSwagger(route)

	// API version 1.
	api := route.Group("/api/v1")
	{

		// =========================================
		// PUBLIC AUTHENTICATION APIs
		// =========================================
		api.POST("/register", auth.RegisterPassenger)
		api.POST("/login", auth.Login)
		api.POST("/refresh", auth.RefreshToken)
		api.POST("/forgot-password", auth.ForgotPassword)
		api.POST("/verify-reset-otp", auth.VerifyResetOTP)
		api.POST("/reset-password", auth.ResetPassword)
		api.GET("/locations", handlers.GetAllLocations)
		api.GET("/routes", handlers.GetAllRoutes)
		api.GET("/routes/:id", handlers.GetRouteByID)
		api.GET("/routes/:id/stops", handlers.GetRouteStops)

		// =========================================
		// PROTECTED APIs
		// =========================================
		protected := api.Group("")
		protected.Use(
			middleware.AuthMiddleware(),
			auth.RequireActiveAccount(),
		)
		{

			// Authentication / Profile.
			protected.POST("/logout", auth.Logout)
			protected.GET("/me", auth.GetProfile)
			protected.PUT("/me", auth.UpdateProfile)
			protected.PATCH("/change-password", auth.ChangePassword)

			// Location, route, and stop management is restricted to administrators.
			admin := protected.Group("")
			admin.Use(auth.RequireAdmin())
			admin.POST("/locations", handlers.CreateLocation)
			admin.PUT("/locations/:id", handlers.UpdateLocation)
			admin.DELETE("/locations/:id", handlers.DeleteLocation)
			admin.POST("/routes", handlers.CreateRoute)
			admin.PUT("/routes/:id", handlers.UpdateRoute)
			admin.PATCH("/routes/:id/status", handlers.UpdateRouteStatus)
			admin.POST("/routes/:id/stops", handlers.CreateRouteStop)
			admin.PUT("/routes/:id/stops/:stopId", handlers.UpdateRouteStop)
			admin.DELETE("/routes/:id/stops/:stopId", handlers.DeleteRouteStop)

			// =========================================
			// PASSENGER MANAGEMENT (ADMIN)
			// =========================================
			passenger := protected.Group("")
			passenger.Use(auth.RequireAdmin())
			{
				passenger.GET("/passengers", handlers.GetAllPassenger)
				passenger.POST("/passenger", handlers.CreatePassenger)
				passenger.PUT("/passenger/:id", handlers.UpdatePassenger)
				passenger.DELETE("/passenger/:id", handlers.DeletePassenger)
			}

			// =========================================
			// STAFF MANAGEMENT (ADMIN)
			// =========================================
			staff := protected.Group("/staff")
			staff.Use(auth.RequireAdmin())
			{
				staff.GET("", handlers.GetAllStaff)
				staff.GET("/:id", handlers.GetStaffByID)
				staff.POST("", handlers.CreateStaff)
				staff.PUT("/:id", handlers.UpdateStaff)
				staff.PATCH("/:id/status", handlers.UpdateStaffStatus)
				staff.POST("/:id/reset-password", handlers.ResetStaffPassword)
			}

			// =========================================
			// DRIVER MANAGEMENT (STAFF)
			// =========================================
			drivers := protected.Group("/drivers")
			drivers.Use(auth.RequireStaff())
			{
				drivers.GET("", handlers.GetAllDrivers)
				drivers.GET("/:id", handlers.GetDriverByID)
			}

			// =========================================
			// ROLE & PERMISSION MANAGEMENT (ADMIN)
			// =========================================
			role := protected.Group("")
			role.Use(auth.RequireAdmin())
			{
				// Role management.
				role.GET("/roles", handlers.GetAllRoles)

				// Permission management.
				role.GET("/roles/:id/permissions", handlers.GetRolePermissions)
				role.PUT("/roles/:id/permissions", handlers.UpdateRolePermissions)

				// List all available permissions.
				role.GET("/permissions", handlers.GetAllPermissions)
			}

			// =========================================
			// VEHICLE MANAGEMENT
			// =========================================
			vehicleTypes := protected.Group("/vehicle-types")
			{
				vehicleTypes.GET("", auth.RequireStaff(), handlers.GetAllVehicleTypes)
				vehicleTypes.POST("", auth.RequireAdmin(), handlers.CreateVehicleType)
				vehicleTypes.PUT("/:id", auth.RequireAdmin(), handlers.UpdateVehicleType)
				vehicleTypes.DELETE("/:id", auth.RequireAdmin(), handlers.DeleteVehicleType)
			}
			vehicles := protected.Group("/vehicles")
			{
				// STAFF can view vehicles.
				vehicles.GET("", auth.RequireStaff(), handlers.GetAllVehicles)
				vehicles.GET("/:id", auth.RequireStaff(), handlers.GetVehicleByID)

				// ADMIN only.
				vehicles.POST("", auth.RequireAdmin(), handlers.CreateVehicle)
				vehicles.PUT("/:id", auth.RequireAdmin(), handlers.UpdateVehicle)
				vehicles.PATCH("/:id/status", auth.RequireAdmin(), handlers.UpdateVehicleStatus)

				// Seat management.
				vehicles.GET("/:id/seats", auth.RequireStaff(), handlers.GetVehicleSeats)
				vehicles.POST("/:id/seats/generate", auth.RequireAdmin(), handlers.GenerateVehicleSeats)
				vehicles.PUT("/:id/seats", auth.RequireAdmin(), handlers.ReplaceVehicleSeats)
				vehicles.DELETE("/:id/seats/:seatId", auth.RequireAdmin(), handlers.DeleteVehicleSeat)
			}

			// =========================================
			// TRIP SEARCH (PUBLIC)
			// =========================================
			publicTrips := api.Group("/trips")
			{
				// Search available trips.
				publicTrips.GET("/search", handlers.SearchTrips)
				// Get trip details.
				publicTrips.GET("/:id", handlers.GetTripByID)
				// Get trip seat map.
				publicTrips.GET("/:id/seats", handlers.GetTripSeats)
			}

			// =========================================
			// TRIP MANAGEMENT (STAFF / ADMIN)
			// =========================================
			trips := protected.Group("/trips")
			{
				// STAFF can view trips.
				trips.GET("", auth.RequireStaff(), handlers.GetAllTrips)
				trips.POST("/:id/seats/hold", middleware.RequireUserType("passenger"), handlers.HoldTripSeats)
				trips.DELETE("/:id/seats/hold", middleware.RequireUserType("passenger"), handlers.ReleaseTripSeatHolds)
				// ADMIN only.
				trips.POST("", auth.RequireAdmin(), handlers.CreateTrip)
				trips.PUT("/:id", auth.RequireAdmin(), handlers.UpdateTrip)
				trips.PATCH("/:id/cancel", auth.RequireAdmin(), handlers.CancelTrip)
			}

			// Passenger booking creation and history.
			bookings := protected.Group("/bookings", middleware.RequireUserType("passenger"))
			bookings.POST("", handlers.CreateBooking)
			bookings.GET("/my", handlers.GetMyBookings)
			protected.GET("/bookings", auth.RequireStaff(), handlers.GetAllBookings)
			protected.GET("/bookings/:id", auth.GetBookingByID)
			protected.POST("/bookings/:id/cancel", auth.CancelBooking)
			protected.POST("/bookings/check-in", auth.CheckInBooking)
			protected.GET("/payment-methods", handlers.GetPaymentMethods)

			// =========================================
			// DRIVER TRIP MANAGEMENT
			// =========================================
			driverTrips := protected.Group("/driver/trips")
			driverTrips.Use(auth.RequireDriver())
			{
				// Get trips assigned to the logged-in driver.
				driverTrips.GET("", handlers.GetMyTrips)

				// Get confirmed passengers for an assigned trip.
				driverTrips.GET("/:id/passengers", handlers.GetTripPassengers)

				// Start an assigned trip.
				driverTrips.POST("/:id/start", handlers.StartTrip)

				// Complete an assigned trip.
				driverTrips.POST("/:id/complete", handlers.CompleteTrip)
			}

		}
	}
}
