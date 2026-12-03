package routes

import (
	"log"
	"net/http"
	"transport_api/config"
	_ "transport_api/docs"
	"transport_api/handlers"
	"transport_api/middleware"

	"github.com/gin-gonic/gin"
	swaggerFiles "github.com/swaggo/files"
	ginSwagger "github.com/swaggo/gin-swagger"
)

const swaggerInitializer = `
window.onload = function () {
  window.ui = SwaggerUIBundle({
    url: "doc.json",
    dom_id: "#swagger-ui",
    validatorUrl: null,
    oauth2RedirectUrl: window.location.protocol + "//" + window.location.host +
      window.location.pathname.split("/").slice(0, -1).join("/") + "/oauth2-redirect.html",
    persistAuthorization: false,
    presets: [SwaggerUIBundle.presets.apis, SwaggerUIStandalonePreset],
    plugins: [SwaggerUIBundle.plugins.DownloadUrl],
    layout: "StandaloneLayout",
    docExpansion: "list",
    deepLinking: true,
    defaultModelsExpandDepth: -1,
    requestInterceptor: function (request) {
      const headers = request.headers || {};
      const key = Object.keys(headers).find(function (name) {
        return name.toLowerCase() === "authorization";
      });
      if (key && typeof headers[key] === "string") {
        const token = headers[key].trim();
        if (/^[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+$/.test(token)) {
          headers[key] = "Bearer " + token;
        }
      }
      return request;
    }
  });
};
`

func registerSwagger(route *gin.Engine) {
	swagger := ginSwagger.WrapHandler(
		swaggerFiles.Handler,
		ginSwagger.DocExpansion("list"),
		ginSwagger.DefaultModelsExpandDepth(-1),
	)
	route.GET("/swagger/*any", func(c *gin.Context) {
		if c.Param("any") == "/swagger-initializer.js" {
			c.Data(http.StatusOK, "application/javascript; charset=utf-8", []byte(swaggerInitializer))
			return
		}
		swagger(c)
	})
}

func SetupRoutes(route *gin.Engine) {

	// Initialize the password-reset mailer.
	mailer, err := handlers.NewResendMailerFromEnv()
	if err != nil {
		log.Fatalf("Authentication configuration: %v", err)
	}

	payments := handlers.NewPayWayHandler(config.DB)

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
		api.POST("/payments/callback", payments.PaymentCallback)
		api.GET("/locations", handlers.GetAllLocations)
		api.GET("/stations", handlers.GetStations)
		api.GET("/routes", handlers.GetAllRoutes)
		api.GET("/routes/:id", handlers.GetRouteByID)
		api.GET("/routes/:id/stations", handlers.GetRouteStations)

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
			admin.POST("/stations", handlers.CreateStation)
			admin.PUT("/stations/:id", handlers.UpdateStation)
			admin.DELETE("/stations/:id", handlers.DeleteStation)
			admin.POST("/routes", handlers.CreateRoute)
			admin.PUT("/routes/:id", handlers.UpdateRoute)
			admin.PATCH("/routes/:id/status", handlers.UpdateRouteStatus)

			// =========================================
			// PASSENGER MANAGEMENT (ADMIN)
			// =========================================
			passenger := protected.Group("")
			passenger.Use(auth.RequireAdmin())
			{
				passenger.GET("/passengers", handlers.GetAllPassenger)
				passenger.GET("/passenger/:id", handlers.GetPassengerByID)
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
			protected.POST("/payments/gen_qr", middleware.RequireUserType("passenger"), payments.GeneratePaymentQR)
			protected.GET("/payments/:tran_id", middleware.RequireUserType("passenger"), payments.GetPaymentStatus)
			protected.POST("/payments/:tran_id/verify", middleware.RequireUserType("passenger"), payments.VerifyPayment)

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
