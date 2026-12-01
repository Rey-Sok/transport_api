
package middleware

import (
	"os"
	"strings"
	"time"

	"github.com/gin-contrib/cors"
	"github.com/gin-gonic/gin"
)

func CORSMiddleware() gin.HandlerFunc {
	// Get allowed origins from environment variables.
	origins := os.Getenv("CORS_ALLOWED_ORIGINS")

	// Default origins for local development.
	if origins == "" {
		origins = "http://localhost:3000,http://localhost:8080"
	}

	// Split origins into a slice.
	allowedOrigins := strings.Split(origins, ",")

	// Remove unnecessary spaces.
	for i := range allowedOrigins {
		allowedOrigins[i] = strings.TrimSpace(allowedOrigins[i])
	}

	// CORS configuration.
	config := cors.Config{
		AllowOrigins: allowedOrigins,
		AllowMethods:     []string{"GET", "POST", "PUT", "DELETE"},
		AllowHeaders:     []string{"Origin", "Content-Type", "Authorization"},
		ExposeHeaders:    []string{"Content-Length"},
		AllowCredentials: true,
		MaxAge:           12 * time.Hour,
	}

	return cors.New(config)
}
