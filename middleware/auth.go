package middleware

import (
	"net/http"
	"strings"

	"transport_api/pkg"

	"github.com/gin-gonic/gin"
)

// AuthMiddleware verifies the JWT token before allowing access to protected APIs.
func AuthMiddleware() gin.HandlerFunc {

	return func(c *gin.Context) {

		// Get Authorization header from the request.
		// Example: Authorization: Bearer eyJhbGciOiJIUzI1Ni...
		authHeader := c.GetHeader("Authorization")

		// Reject the request if the Authorization header is missing.
		if authHeader == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "Authorization token is required",
			})
			c.Abort()
			return
		}

		// Split the header into two parts: Bearer and token.
		parts := strings.SplitN(authHeader, " ", 2)

		// Validate the Bearer token format.
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || parts[1] == "" {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "Invalid authorization format",
			})
			c.Abort()
			return
		}

		// Extract the JWT token.
		tokenString := parts[1]

		// Validate token signature and expiration.
		claims, err := pkg.ValidateAccessToken(tokenString)
		if err != nil {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "Invalid or expired token",
			})
			c.Abort()
			return
		}

		// Store authenticated user information in Gin context.
		// Other handlers and middleware can access these values.
		c.Set("user_id", claims.UserID)
		c.Set("user_type", claims.UserType)
		c.Set("auth_version", claims.AuthVersion)

		// Continue to the next middleware or handler.
		c.Next()
	}
}

// RequireUserType checks whether the authenticated user has the required user type.
func RequireUserType(requiredType string) gin.HandlerFunc {

	return func(c *gin.Context) {

		// Get user type stored by AuthMiddleware.
		userType, exists := c.Get("user_type")

		// Reject requests without authenticated user information.
		if !exists {
			c.JSON(http.StatusUnauthorized, gin.H{
				"success": false,
				"message": "Unauthorized",
			})
			c.Abort()
			return
		}

		// Check whether the user's type matches the required type.
		if userType != requiredType {
			c.JSON(http.StatusForbidden, gin.H{
				"success": false,
				"message": "You do not have permission to access this resource",
			})
			c.Abort()
			return
		}

		// Continue if the user has the required permission.
		c.Next()
	}
}
