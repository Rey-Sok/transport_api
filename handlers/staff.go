package handlers

import (
	"errors"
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
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type staffCreateRequest struct {
	FirstName     string  `json:"first_name" binding:"required,max=50"`
	LastName      string  `json:"last_name" binding:"required,max=50"`
	Email         string  `json:"email" binding:"required,email,max=255"`
	Password      string  `json:"password" binding:"required"`
	PhoneNumber   *string `json:"phone_number" binding:"omitempty,max=20"`
	Role          string  `json:"role" binding:"required,oneof=STAFF DRIVER"`
	LicenseNumber *string `json:"license_number" binding:"omitempty,max=50"`
	LicenseExpiry *string `json:"license_expiry"`
}

type staffUpdateRequest struct {
	FirstName     *string `json:"first_name" binding:"omitempty,max=50"`
	LastName      *string `json:"last_name" binding:"omitempty,max=50"`
	Email         *string `json:"email" binding:"omitempty,email,max=255"`
	PhoneNumber   *string `json:"phone_number" binding:"omitempty,max=20"`
	Role          *string `json:"role" binding:"omitempty,oneof=STAFF DRIVER ADMIN"`
	LicenseNumber *string `json:"license_number" binding:"omitempty,max=50"`
	LicenseExpiry *string `json:"license_expiry"`
}

type SwaggerPasswordRequest struct {
	NewPassword string `json:"new_password" binding:"required"`
}

type SwaggerStatusRequest struct {
	Status string `json:"status" binding:"required"`
}

type staffView struct {
	models.Staff `gorm:"embedded"`
	Role         string     `gorm:"column:role" json:"role"`
	License      *string    `gorm:"column:license_number" json:"license_number,omitempty"`
	Expiry       *time.Time `gorm:"column:license_expiry" json:"license_expiry,omitempty"`
	DriverStatus *string    `gorm:"column:driver_status" json:"driver_status,omitempty"`
	RatingAvg    *float64   `gorm:"column:rating_avg" json:"rating_avg,omitempty"`
}

type SwaggerDriverDetails struct {
	Driver   staffView     `json:"driver"`
	Trips    []models.Trip `json:"trips"`
	TripMeta pkg.Meta      `json:"trip_meta"`
}

// staffQuery joins the driver record only while the account has the DRIVER role.
func staffQuery(db *gorm.DB) *gorm.DB {
	return db.Table("staff").
		Select("staff.*, role.role_name AS role, driver.license_number, driver.license_expiry, driver.status AS driver_status, driver.rating_avg").
		Joins("JOIN role ON role.role_id = staff.role_id").
		Joins("LEFT JOIN driver ON driver.staff_id = staff.staff_id AND UPPER(role.role_name) = 'DRIVER'")
}

func staffError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Staff member or driver not found")
	case authIsUniqueViolation(err):
		pkg.Fail(c, http.StatusConflict, "ALREADY_EXISTS", "Email or license number is already in use")
	default:
		var ae *authError
		if errors.As(err, &ae) {
			pkg.Fail(c, ae.Status, ae.Code, ae.Message)
			return
		}
		log.Printf("staff: database or operation error: %v", err)
		pkg.Fail(c, http.StatusInternalServerError, "INTERNAL_ERROR", "Staff operation failed")
	}
}

func staffBadRequest(c *gin.Context, message string) {
	pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", message)
}

func staffID(c *gin.Context) (int, bool) {
	id, err := strconv.Atoi(c.Param("id"))
	if err != nil || id <= 0 {
		staffBadRequest(c, "Invalid staff ID")
		return 0, false
	}
	return id, true
}

func staffPage(c *gin.Context) (pkg.PageQuery, bool) {
	var q pkg.PageQuery
	if err := c.ShouldBindQuery(&q); err != nil {
		staffBadRequest(c, "page and per_page must be positive integers")
		return q, false
	}
	return q, true
}

func staffRole(db *gorm.DB, name string) (models.Role, error) {
	var role models.Role
	err := db.Where("UPPER(role_name) = ?", name).First(&role).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return role, newAuthErr(http.StatusBadRequest, "ROLE_NOT_FOUND", "Requested role is not configured")
	}
	return role, err
}

func staffRead(db *gorm.DB, id int, driverOnly bool) (staffView, error) {
	var view staffView
	query := staffQuery(db).Where("staff.staff_id = ?", id)
	if driverOnly {
		query = query.Where("UPPER(role.role_name) = ? AND driver.staff_id IS NOT NULL", "DRIVER")
	}
	err := query.Take(&view).Error
	return view, err
}

func staffPasswordValid(password string) bool {
	return utf8.RuneCountInString(password) >= 8 && len(password) <= 72
}

func staffLicense(number, expiry *string) (string, time.Time, error) {
	if number == nil || strings.TrimSpace(*number) == "" || expiry == nil {
		return "", time.Time{}, newAuthErr(400, "INVALID_LICENSE", "Driver license number and expiry are required")
	}
	date, err := time.Parse("2006-01-02", *expiry)
	if err != nil {
		return "", time.Time{}, newAuthErr(400, "INVALID_LICENSE", "License expiry must use YYYY-MM-DD")
	}
	return strings.TrimSpace(*number), date, nil
}

// GetAllStaff supports role and account-status filtering with pagination.
// @Summary Get All Staff
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Param role query string false "Role filter"
// @Param status query string false "Status filter"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff [get]
func GetAllStaff(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	role, status := strings.ToUpper(c.Query("role")), c.Query("status")
	if role != "" && role != "STAFF" && role != "DRIVER" && role != "ADMIN" {
		staffBadRequest(c, "Invalid role")
		return
	}
	if status != "" && status != "active" && status != "suspended" && status != "inactive" {
		staffBadRequest(c, "Invalid status")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	query := staffQuery(db)
	if role != "" {
		query = query.Where("UPPER(role.role_name) = ?", role)
	}
	if status != "" {
		query = query.Where("staff.status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		staffError(c, err)
		return
	}
	var items []staffView
	if err := query.Order("staff.created_at DESC, staff.staff_id DESC").Limit(page.Limit()).Offset(page.Offset()).Scan(&items).Error; err != nil {
		staffError(c, err)
		return
	}
	if items == nil {
		items = []staffView{}
	}
	pkg.OKWithMeta(c, items, pkg.NewMeta(page, total))
}

// @Summary Get Staff By ID
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff/{id} [get]
func GetStaffByID(c *gin.Context) {
	id, ok := staffID(c)
	if !ok {
		return
	}
	view, err := staffRead(config.DB.WithContext(c.Request.Context()), id, false)
	if err != nil {
		staffError(c, err)
		return
	}
	pkg.OK(c, view)
}

// CreateStaff inserts both records in the same transaction for drivers.
// @Summary Create Staff
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Accept json
// @Param request body handlers.staffCreateRequest true "Request body"
// @Success 201 {object} pkg.Response{data=staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff [post]
func CreateStaff(c *gin.Context) {
	var req staffCreateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		staffBadRequest(c, "Invalid staff information")
		return
	}
	if strings.TrimSpace(req.FirstName) == "" || strings.TrimSpace(req.LastName) == "" || !staffPasswordValid(req.Password) {
		staffBadRequest(c, "Names and a password of 8 characters to 72 bytes are required")
		return
	}
	var license string
	var expiry time.Time
	if req.Role == "DRIVER" {
		var err error
		license, expiry, err = staffLicense(req.LicenseNumber, req.LicenseExpiry)
		if err != nil {
			staffError(c, err)
			return
		}
	} else if req.LicenseNumber != nil || req.LicenseExpiry != nil {
		staffBadRequest(c, "License information is only allowed for drivers")
		return
	}
	hash, err := pkg.HashPassword(req.Password)
	if err != nil {
		staffError(c, err)
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	var staff models.Staff
	err = db.Transaction(func(tx *gorm.DB) error {
		role, err := staffRole(tx, req.Role)
		if err != nil {
			return err
		}
		staff = models.Staff{RoleID: role.RoleID, FirstName: strings.TrimSpace(req.FirstName),
			LastName: strings.TrimSpace(req.LastName), Email: authNormalizeEmail(req.Email),
			PasswordHash: hash, PhoneNumber: req.PhoneNumber, Status: models.AccountStatusActive}
		if err := tx.Create(&staff).Error; err != nil {
			return err
		}
		if req.Role == "DRIVER" {
			return tx.Create(&models.Driver{StaffID: staff.StaffID, LicenseNumber: license,
				LicenseExpiry: expiry, Status: models.DriverStatusAvailable}).Error
		}
		return nil
	})
	if err != nil {
		staffError(c, err)
		return
	}
	view, err := staffRead(db, staff.StaffID, false)
	if err != nil {
		staffError(c, err)
		return
	}
	pkg.OKWithStatus(c, http.StatusCreated, view)
}

// UpdateStaff preserves old driver records because trips reference them.
// @Summary Update Staff
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Accept json
// @Param request body handlers.staffUpdateRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff/{id} [put]
func UpdateStaff(c *gin.Context) {
	id, ok := staffID(c)
	if !ok {
		return
	}
	var req staffUpdateRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		staffBadRequest(c, "Invalid staff information")
		return
	}
	if (req.FirstName != nil && strings.TrimSpace(*req.FirstName) == "") ||
		(req.LastName != nil && strings.TrimSpace(*req.LastName) == "") {
		staffBadRequest(c, "Names cannot be empty")
		return
	}
	if req.FirstName == nil && req.LastName == nil && req.Email == nil && req.PhoneNumber == nil &&
		req.Role == nil && req.LicenseNumber == nil && req.LicenseExpiry == nil {
		staffBadRequest(c, "No fields to update")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	err := db.Transaction(func(tx *gorm.DB) error {
		var staff models.Staff
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", id).Error; err != nil {
			return err
		}
		var currentRole models.Role
		if err := tx.First(&currentRole, "role_id = ?", staff.RoleID).Error; err != nil {
			return err
		}
		roleName := strings.ToUpper(currentRole.RoleName)
		updates := map[string]any{}
		if req.Role != nil {
			role, err := staffRole(tx, *req.Role)
			if err != nil {
				return err
			}
			roleName = *req.Role
			updates["role_id"] = role.RoleID
		}
		if req.FirstName != nil {
			updates["first_name"] = strings.TrimSpace(*req.FirstName)
		}
		if req.LastName != nil {
			updates["last_name"] = strings.TrimSpace(*req.LastName)
		}
		if req.Email != nil {
			email := authNormalizeEmail(*req.Email)
			updates["email"] = email
			if !strings.EqualFold(staff.Email, email) {
				if err := tx.Model(&models.PasswordResetToken{}).Where("staff_id = ? AND used_at IS NULL", id).
					Update("used_at", time.Now()).Error; err != nil {
					return err
				}
				if err := invalidateResetOTPs(tx, userTypeStaff, id); err != nil {
					return err
				}
			}
		}
		if req.PhoneNumber != nil {
			updates["phone_number"] = *req.PhoneNumber
		}
		if roleName != "DRIVER" && (req.LicenseNumber != nil || req.LicenseExpiry != nil) {
			return newAuthErr(400, "INVALID_LICENSE", "License information is only allowed for drivers")
		}
		if roleName == "DRIVER" {
			var driver models.Driver
			err := tx.First(&driver, "staff_id = ?", id).Error
			if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
				return err
			}
			if errors.Is(err, gorm.ErrRecordNotFound) {
				number, expiry, err := staffLicense(req.LicenseNumber, req.LicenseExpiry)
				if err != nil {
					return err
				}
				if err := tx.Create(&models.Driver{StaffID: id, LicenseNumber: number, LicenseExpiry: expiry, Status: models.DriverStatusAvailable}).Error; err != nil {
					return err
				}
			} else if req.LicenseNumber != nil || req.LicenseExpiry != nil {
				number, expiry := driver.LicenseNumber, driver.LicenseExpiry.Format("2006-01-02")
				if req.LicenseNumber != nil {
					number = *req.LicenseNumber
				}
				if req.LicenseExpiry != nil {
					expiry = *req.LicenseExpiry
				}
				number, date, err := staffLicense(&number, &expiry)
				if err != nil {
					return err
				}
				if err := tx.Model(&driver).Updates(map[string]any{"license_number": number, "license_expiry": date}).Error; err != nil {
					return err
				}
			}
		}
		if len(updates) > 0 {
			return tx.Model(&staff).Updates(updates).Error
		}
		return nil
	})
	if err != nil {
		staffError(c, err)
		return
	}
	view, err := staffRead(db, id, false)
	if err != nil {
		staffError(c, err)
		return
	}
	pkg.OK(c, view)
}

// UpdateStaffStatus revokes tokens and bumps the access-token version on suspension.
// @Summary Update Staff Status
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerStatusRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response{data=staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff/{id}/status [patch]
func UpdateStaffStatus(c *gin.Context) {
	id, ok := staffID(c)
	if !ok {
		return
	}
	var req struct {
		Status string `json:"status" binding:"required,oneof=active suspended"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		staffBadRequest(c, "Status must be active or suspended")
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	err := db.Transaction(func(tx *gorm.DB) error {
		var staff models.Staff
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", id).Error; err != nil {
			return err
		}
		updates := map[string]any{"status": req.Status}
		if req.Status == "suspended" {
			updates["auth_version"] = gorm.Expr("auth_version + 1")
			if err := revokeStaffSessions(tx, id); err != nil {
				return err
			}
		}
		return tx.Model(&staff).Updates(updates).Error
	})
	if err != nil {
		staffError(c, err)
		return
	}
	view, err := staffRead(db, id, false)
	if err != nil {
		staffError(c, err)
		return
	}
	pkg.OK(c, view)
}

// ResetStaffPassword invalidates access, refresh, and outstanding reset tokens atomically.
// @Summary Reset Staff Password
// @Description Access: ADMIN.
// @Security BearerAuth
// @Tags Staff
// @Produce json
// @Accept json
// @Param request body handlers.SwaggerPasswordRequest true "Request body"
// @Param id path int true "id"
// @Success 200 {object} pkg.Response "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/staff/{id}/reset-password [post]
func ResetStaffPassword(c *gin.Context) {
	id, ok := staffID(c)
	if !ok {
		return
	}
	var req struct {
		NewPassword string `json:"new_password" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil || !staffPasswordValid(req.NewPassword) {
		staffBadRequest(c, "Password must be at least 8 characters and at most 72 bytes")
		return
	}
	hash, err := pkg.HashPassword(req.NewPassword)
	if err != nil {
		staffError(c, err)
		return
	}
	err = config.DB.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var staff models.Staff
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", id).Error; err != nil {
			return err
		}
		if err := tx.Model(&staff).Updates(map[string]any{"password_hash": hash, "auth_version": gorm.Expr("auth_version + 1")}).Error; err != nil {
			return err
		}
		return revokeStaffSessions(tx, id)
	})
	if err != nil {
		staffError(c, err)
		return
	}
	pkg.OK(c, gin.H{"message": "Password reset successfully"})
}

func revokeStaffSessions(tx *gorm.DB, id int) error {
	now := time.Now()
	if err := tx.Model(&models.RefreshToken{}).Where("staff_id = ? AND revoked_at IS NULL", id).
		Update("revoked_at", now).Error; err != nil {
		return err
	}
	if err := tx.Model(&models.PasswordResetToken{}).Where("staff_id = ? AND used_at IS NULL", id).
		Update("used_at", now).Error; err != nil {
		return err
	}
	return invalidateResetOTPs(tx, userTypeStaff, id)
}

// RequireStaff grants driver-management access only to active STAFF and ADMIN accounts.
func (h *AuthHandler) RequireStaff() gin.HandlerFunc {
	return func(c *gin.Context) {
		userType, id, ok := authIdentity(c)
		if !ok {
			c.Abort()
			return
		}
		if userType != userTypeStaff {
			pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Staff access required")
			c.Abort()
			return
		}
		var staff models.Staff
		if err := h.db.WithContext(c.Request.Context()).First(&staff, "staff_id = ?", id).Error; err != nil {
			staffError(c, err)
			c.Abort()
			return
		}
		role, err := h.roleName(staff.RoleID)
		if err != nil {
			staffError(c, err)
			c.Abort()
			return
		}
		if role != "STAFF" && role != "ADMIN" {
			pkg.Fail(c, http.StatusForbidden, "FORBIDDEN", "Staff access required")
			c.Abort()
			return
		}
		c.Next()
	}
}

// @Summary Get All Drivers
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Drivers
// @Produce json
// @Param status query string false "Status filter"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=[]staffView} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/drivers [get]
func GetAllDrivers(c *gin.Context) {
	page, ok := staffPage(c)
	if !ok {
		return
	}
	status := c.Query("status")
	if status != "" && status != "available" && status != "on_trip" && status != "off_duty" {
		staffBadRequest(c, "Invalid driver status")
		return
	}
	query := staffQuery(config.DB.WithContext(c.Request.Context())).
		Where("UPPER(role.role_name) = ? AND driver.staff_id IS NOT NULL", "DRIVER")
	if status != "" {
		query = query.Where("driver.status = ?", status)
	}
	var total int64
	if err := query.Count(&total).Error; err != nil {
		staffError(c, err)
		return
	}
	var drivers []staffView
	if err := query.Order("staff.staff_id ASC").Limit(page.Limit()).Offset(page.Offset()).Scan(&drivers).Error; err != nil {
		staffError(c, err)
		return
	}
	if drivers == nil {
		drivers = []staffView{}
	}
	pkg.OKWithMeta(c, drivers, pkg.NewMeta(page, total))
}

// @Summary Get Driver By ID
// @Description Access: STAFF or ADMIN.
// @Security BearerAuth
// @Tags Drivers
// @Produce json
// @Param id path int true "id"
// @Param page query integer false "Page number, default 1"
// @Param per_page query integer false "Page size, default 10, maximum 100"
// @Success 200 {object} pkg.Response{data=SwaggerDriverDetails} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/drivers/{id} [get]
func GetDriverByID(c *gin.Context) {
	id, ok := staffID(c)
	if !ok {
		return
	}
	page, ok := staffPage(c)
	if !ok {
		return
	}
	db := config.DB.WithContext(c.Request.Context())
	view, err := staffRead(db, id, true)
	if err != nil {
		staffError(c, err)
		return
	}
	var total int64
	if err := db.Model(&models.Trip{}).Where("driver_id = ?", id).Count(&total).Error; err != nil {
		staffError(c, err)
		return
	}
	var trips []models.Trip
	if err := db.Where("driver_id = ?", id).Order("departure_datetime DESC, trip_id DESC").
		Limit(page.Limit()).Offset(page.Offset()).Find(&trips).Error; err != nil {
		staffError(c, err)
		return
	}
	if trips == nil {
		trips = []models.Trip{}
	}
	pkg.OK(c, gin.H{"driver": view, "trips": trips, "trip_meta": pkg.NewMeta(page, total)})
}
