package pkg

import (
	"errors"
	"os"
	"strconv"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"golang.org/x/crypto/bcrypt"
)

// ============================================
// PASSWORD UTILITY
// ============================================

// HashPassword converts a plain password into a bcrypt hash.
func HashPassword(password string) (string, error) {

	// Check empty password.
	if password == "" {
		return "", errors.New("password cannot be empty")
	}

	// bcrypt supports a maximum of 72 bytes.
	if len([]byte(password)) > 72 {
		return "", errors.New("password must not exceed 72 bytes")
	}

	// Generate password hash.
	hash, err := bcrypt.GenerateFromPassword(
		[]byte(password),
		bcrypt.DefaultCost,
	)
	if err != nil {
		return "", err
	}

	return string(hash), nil
}

// CheckPassword compares a plain password with its bcrypt hash.
func CheckPassword(password string, hashedPassword string) error {

	// Validate input.
	if password == "" || hashedPassword == "" {
		return errors.New("password and hash are required")
	}

	// Compare password with stored hash.
	return bcrypt.CompareHashAndPassword(
		[]byte(hashedPassword),
		[]byte(password),
	)
}

// ============================================
// JWT UTILITY
// ============================================

// Claims defines the data stored inside the JWT payload.
type Claims struct {
	UserID      int    `json:"user_id"`
	UserType    string `json:"user_type"`
	AuthVersion int64  `json:"auth_version,omitempty"`

	jwt.RegisteredClaims
}

// GenerateAccessToken creates a signed JWT access token.
func GenerateAccessToken(userID int, userType string) (string, error) {
	return GenerateAccessTokenWithVersion(userID, userType, 0)
}

// GenerateAccessTokenWithVersion binds staff tokens to the current account version.
func GenerateAccessTokenWithVersion(userID int, userType string, authVersion int64) (string, error) {

	// Validate user information.
	if userID <= 0 {
		return "", errors.New("invalid user ID")
	}

	if userType != "passenger" && userType != "staff" {
		return "", errors.New("invalid user type")
	}

	// Get JWT secret from environment.
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return "", errors.New("JWT_SECRET is not configured")
	}

	// Default access token expiration: 15 minutes.
	expiration := 15

	if value := os.Getenv("JWT_ACCESS_EXPIRATION_MINUTES"); value != "" {
		minutes, err := strconv.Atoi(value)
		if err != nil || minutes <= 0 {
			return "", errors.New("invalid JWT access expiration")
		}
		expiration = minutes
	}

	// Define JWT claims.
	now := time.Now()

	claims := Claims{
		UserID:      userID,
		UserType:    userType,
		AuthVersion: authVersion,
		RegisteredClaims: jwt.RegisteredClaims{
			Subject:   strconv.Itoa(userID),
			IssuedAt:  jwt.NewNumericDate(now),
			ExpiresAt: jwt.NewNumericDate(now.Add(time.Duration(expiration) * time.Minute)),
		},
	}

	// Create JWT token.
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, claims)

	// Sign token with secret key.
	return token.SignedString([]byte(secret))
}

// ValidateAccessToken verifies JWT signature and expiration.
func ValidateAccessToken(tokenString string) (*Claims, error) {

	// Get JWT secret.
	secret := os.Getenv("JWT_SECRET")
	if secret == "" {
		return nil, errors.New("JWT_SECRET is not configured")
	}

	// Parse and validate JWT.
	token, err := jwt.ParseWithClaims(
		tokenString,
		&Claims{},
		func(token *jwt.Token) (any, error) {

			// Only accept HS256 algorithm.
			if token.Method != jwt.SigningMethodHS256 {
				return nil, errors.New("unexpected signing method")
			}

			return []byte(secret), nil
		},
	)

	if err != nil {
		return nil, err
	}

	// Check token validity.
	claims, ok := token.Claims.(*Claims)
	if !ok || !token.Valid {
		return nil, errors.New("invalid access token")
	}

	// Validate user ID.
	if claims.UserID <= 0 {
		return nil, errors.New("invalid user ID in token")
	}

	// Validate user type.
	if claims.UserType != "passenger" && claims.UserType != "staff" {
		return nil, errors.New("invalid user type in token")
	}

	return claims, nil
}
