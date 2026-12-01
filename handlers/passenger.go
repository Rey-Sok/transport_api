package handlers

import (
	"errors"
	"net/http"
	"strings"
	"time"
	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// getAll
// @Summary Get All Passenger
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Passengers
// @Produce json
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]models.Passenger} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/passengers [get]
func GetAllPassenger(c *gin.Context) {
	// 1. Parse pagination query
	var q pkg.PageQuery

	if err := c.ShouldBindQuery(&q); err != nil {
		pkg.Fail(c, http.StatusBadRequest,
			"INVALID_QUERY",
			"page and per_page must be positive integers",
		)
		return
	}

	// 2. Get request context
	ctx := c.Request.Context()

	// 3. Count total passengers
	var total int64

	if err := config.DB.WithContext(ctx).
		Model(&models.Passenger{}).
		Count(&total).Error; err != nil {

		pkg.Fail(c, http.StatusInternalServerError,
			"DATABASE_ERROR",
			"Failed to count passengers",
		)
		return
	}

	// 4. Get passengers with pagination
	var passengers []models.Passenger

	if err := config.DB.WithContext(ctx).
		Order("created_at DESC").
		Order("passenger_id DESC").
		Limit(q.Limit()).
		Offset(q.Offset()).
		Find(&passengers).Error; err != nil {

		pkg.Fail(c, http.StatusInternalServerError,
			"DATABASE_ERROR",
			"Failed to get passengers",
		)
		return
	}

	// 5. Return API response with pagination metadata
	pkg.OKWithMeta(c, passengers, pkg.NewMeta(q, total))
}

// ---------- dto ----------------
type CreatePassengerRequest struct {
	FirstName   string         `json:"first_name" binding:"required"`
	LastName    string         `json:"last_name" binding:"required"`
	Gender      *models.Gender `json:"gender"`
	Nationality *string        `json:"nationality"`
	Email       string         `json:"email" binding:"required,email"`
	Password    string         `json:"password" binding:"required,min=6"`
	PhoneNumber *string        `json:"phone_number"`
}

// create passanger
// @Summary Create Passenger
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Passengers
// @Produce json
// @Accept json
// @Param request body handlers.CreatePassengerRequest true "Request body"
// @Success 201 {object} pkg.Response{data=models.Passenger} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/passenger [post]
func CreatePassenger(c *gin.Context) {
	var req CreatePassengerRequest

	// 1. Validate request
	if err := c.ShouldBindJSON(&req); err != nil {
		pkg.Fail(c, http.StatusBadRequest,
			"INVALID_REQUEST",
			"Please provide valid passenger information",
		)
		return
	}

	// 2. Normalize input
	firstName := strings.TrimSpace(req.FirstName)
	lastName := strings.TrimSpace(req.LastName)
	email := strings.ToLower(strings.TrimSpace(req.Email))

	if firstName == "" || lastName == "" {
		pkg.Fail(c, http.StatusBadRequest,
			"INVALID_REQUEST",
			"First name and last name are required",
		)
		return
	}

	// 3. Hash password
	hashedPassword, err := bcrypt.GenerateFromPassword(
		[]byte(req.Password),
		bcrypt.DefaultCost,
	)
	if err != nil {
		pkg.Fail(c, http.StatusInternalServerError,
			"PASSWORD_ERROR",
			"Failed to secure password",
		)
		return
	}

	// 4. Prepare passenger
	passwordHash := string(hashedPassword)

	passenger := models.Passenger{
		FirstName:    firstName,
		LastName:     lastName,
		Gender:       req.Gender,
		Nationality:  req.Nationality,
		Email:        email,
		PasswordHash: &passwordHash,
		PhoneNumber:  req.PhoneNumber,
		AuthProvider: models.AuthProvider("local"),
		Status:       models.AccountStatus("active"),
	}

	// 5. Create passenger
	err = config.DB.WithContext(c.Request.Context()).
		Create(&passenger).Error

	if err != nil {
		var pgErr *pgconn.PgError

		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			pkg.Fail(c, http.StatusConflict,
				"EMAIL_EXISTS",
				"Email already registered",
			)
			return
		}

		pkg.Fail(c, http.StatusInternalServerError,
			"DATABASE_ERROR",
			"Failed to create passenger",
		)
		return
	}

	// 6. Return success response
	pkg.OKWithStatus(c, http.StatusCreated, passenger)
}

// -----------dto Update Passenger ---------
type UpdatePassengerRequest struct {
	FirstName   *string `json:"first_name"`
	LastName    *string `json:"last_name"`
	Gender      *string `json:"gender"`
	Nationality *string `json:"nationality"`
	Email       *string `json:"email"`
	PhoneNumber *string `json:"phone_number"`
	Password    *string `json:"password"`
}

// update passenger
// @Summary Update Passenger
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Passengers
// @Produce json
// @Accept json
// @Param request body handlers.UpdatePassengerRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=models.Passenger} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/passenger/{id} [put]
func UpdatePassenger(c *gin.Context) {
	// Find passenger by ID from URL parameter.
	id := c.Param("id")

	// Create a variable to store passenger data from database.
	var passenger models.Passenger

	// Find passenger by ID
	if err := config.DB.First(&passenger, id).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Passenger not found")
		return
	}

	// Bind request body
	var input UpdatePassengerRequest

	if err := c.ShouldBindJSON(&input); err != nil {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_INPUT", "Invalid request body")
		return
	}

	// Prepare update fields
	updates := map[string]interface{}{}

	if input.FirstName != nil && *input.FirstName != "" {
		updates["first_name"] = *input.FirstName
	}

	if input.LastName != nil && *input.LastName != "" {
		updates["last_name"] = *input.LastName
	}

	if input.Gender != nil && *input.Gender != "" {
		updates["gender"] = *input.Gender
	}

	if input.Nationality != nil && *input.Nationality != "" {
		updates["nationality"] = *input.Nationality
	}

	if input.Email != nil && *input.Email != "" {
		updates["email"] = *input.Email
	}

	if input.PhoneNumber != nil && *input.PhoneNumber != "" {
		updates["phone_number"] = *input.PhoneNumber
	}

	// Update database
	if len(updates) > 0 {
		err := config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
			var current models.Passenger
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, id).Error; err != nil {
				return err
			}
			if input.Email != nil && *input.Email != "" && !strings.EqualFold(current.Email, *input.Email) {
				if err := tx.Model(&models.PasswordResetToken{}).Where("passenger_id = ? AND used_at IS NULL", current.PassengerID).
					Update("used_at", time.Now()).Error; err != nil {
					return err
				}
				if err := invalidateResetOTPs(tx, userTypePassenger, current.PassengerID); err != nil {
					return err
				}
			}
			return tx.Model(&current).Updates(updates).Error
		})
		if err != nil {
			pkg.Fail(c, http.StatusInternalServerError, "UPDATE_FAILED", "Failed to update passenger")
			return
		}
	}

	// Get updated passenger
	if err := config.DB.First(&passenger, id).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, "FETCH_FAILED", "Failed to fetch updated passenger")
		return
	}

	pkg.OK(c, passenger)
}

// delete passanger
// @Summary Delete Passenger
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Passengers
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/passenger/{id} [delete]
func DeletePassenger(c *gin.Context) {
	id := c.Param("id")

	var passenger models.Passenger

	// Find passenger
	if err := config.DB.First(&passenger, id).Error; err != nil {
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Passenger not found")
		return
	}

	// Delete passenger
	if err := config.DB.Delete(&passenger).Error; err != nil {
		pkg.Fail(c, http.StatusInternalServerError, "DELETE_FAILED", "Failed to delete passenger")
		return
	}

	pkg.OK(c, gin.H{
		"message": "Passenger deleted successfully",
	})
}
