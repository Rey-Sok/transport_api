package handlers

import (
	"errors"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const authStatusActive = "active"

const (
	userTypePassenger = "passenger"
	userTypeStaff     = "staff"
	rolePassenger     = "PASSENGER"
	roleDriver        = "DRIVER"
)

// ============================================
// Request / response types (private to auth)
// ============================================

type authRegisterReq struct {
	FirstName   string  `json:"first_name" binding:"required,max=50"`
	LastName    string  `json:"last_name" binding:"required,max=50"`
	Email       string  `json:"email" binding:"required,email,max=255"`
	Password    string  `json:"password" binding:"required,min=8"`
	PhoneNumber *string `json:"phone_number" binding:"omitempty,max=20"`
	Gender      *string `json:"gender" binding:"omitempty,oneof=MALE FEMALE OTHER"`
	Nationality *string `json:"nationality" binding:"omitempty,max=50"`
	DateOfBirth *string `json:"date_of_birth" binding:"omitempty,datetime=2006-01-02"`
}

type authLoginReq struct {
	Email    string `json:"email" binding:"required,email"`
	Password string `json:"password" binding:"required"`
	UserType string `json:"user_type" binding:"required,oneof=passenger staff"`
}

type authRefreshReq struct {
	RefreshToken string `json:"refresh_token" binding:"required"`
}

// Passenger may set every field. Staff may only set first_name, last_name, phone_number.
type authUpdateProfileReq struct {
	FirstName    string  `json:"first_name" binding:"required,max=50"`
	LastName     string  `json:"last_name" binding:"required,max=50"`
	PhoneNumber  *string `json:"phone_number" binding:"omitempty,max=20"`
	Gender       *string `json:"gender" binding:"omitempty,oneof=MALE FEMALE OTHER"`
	Nationality  *string `json:"nationality" binding:"omitempty,max=50"`
	DateOfBirth  *string `json:"date_of_birth" binding:"omitempty,datetime=2006-01-02"`
	ProfileImage *string `json:"profile_image" binding:"omitempty,max=255"`
}

type authChangePasswordReq struct {
	CurrentPassword string `json:"current_password" binding:"required"`
	NewPassword     string `json:"new_password" binding:"required,min=8"`
}

type authForgotReq struct {
	Email    string `json:"email" binding:"required,email,max=255"`
	UserType string `json:"user_type" binding:"required,oneof=passenger staff"`
}

type authResetReq struct {
	ResetToken  string `json:"reset_token" binding:"required"`
	NewPassword string `json:"new_password" binding:"required,min=8"`
}

type authTokenPair struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"` // access token lifetime in seconds
}

type authResponse struct {
	User   any           `json:"user"`
	Tokens authTokenPair `json:"tokens"`
}

type SwaggerAuthResponse struct {
	Success bool   `json:"success"`
	Message string `json:"message"`
	Data    any    `json:"data,omitempty"`
}

type SwaggerErrorResponse struct {
	Success bool           `json:"success"`
	Code    string         `json:"code,omitempty"`
	Message string         `json:"message,omitempty"`
	Details string         `json:"details,omitempty"`
	Error   *pkg.ErrorInfo `json:"error,omitempty"`
}

type authPassengerProfile struct {
	UserType     string    `json:"user_type"`
	Role         string    `json:"role"`
	PassengerID  int       `json:"passenger_id"`
	FirstName    string    `json:"first_name"`
	LastName     string    `json:"last_name"`
	Email        string    `json:"email"`
	PhoneNumber  *string   `json:"phone_number,omitempty"`
	Gender       *string   `json:"gender,omitempty"`
	Nationality  *string   `json:"nationality,omitempty"`
	ProfileImage *string   `json:"profile_image,omitempty"`
	AuthProvider string    `json:"auth_provider"`
	CreatedAt    time.Time `json:"created_at"`
}

type authDriverInfo struct {
	LicenseNumber string   `json:"license_number"`
	LicenseExpiry string   `json:"license_expiry"` // YYYY-MM-DD
	Status        string   `json:"status"`
	RatingAvg     *float64 `json:"rating_avg,omitempty"`
}

type authStaffProfile struct {
	UserType    string          `json:"user_type"`
	Role        string          `json:"role"`
	StaffID     int             `json:"staff_id"`
	FirstName   string          `json:"first_name"`
	LastName    string          `json:"last_name"`
	Email       string          `json:"email"`
	PhoneNumber *string         `json:"phone_number,omitempty"`
	Driver      *authDriverInfo `json:"driver,omitempty"` // only when role = DRIVER
}

// ============================================
// Errors
// ============================================

type authError struct {
	Status  int
	Code    string
	Message string
}

func (e *authError) Error() string { return e.Message }

func newAuthErr(status int, code, msg string) *authError {
	return &authError{Status: status, Code: code, Message: msg}
}

var (
	errAuthInvalidCreds    = newAuthErr(401, "invalid_credentials", "Invalid email or password")
	errAuthAccountDisabled = newAuthErr(403, "account_disabled", "Account is not active")
	errAuthInvalidRefresh  = newAuthErr(401, "refresh_token_invalid", "Invalid or expired refresh token")
	errAuthInvalidReset    = newAuthErr(400, "reset_token_invalid", "Invalid or expired reset token")
	errAuthEmailTaken      = newAuthErr(409, "email_taken", "Email is already registered")
	errAuthInternal        = newAuthErr(500, "internal_error", "Something went wrong")
)

func authInternal(err error) error {
	log.Printf("auth: internal error: %v", err)
	return errAuthInternal
}

// authWrap keeps authErrors as-is and hides everything else behind a 500.
func authWrap(err error) error {
	var ae *authError
	if errors.As(err, &ae) {
		return ae
	}
	return authInternal(err)
}

// ============================================
// Mailer
// ============================================

// AuthMailer sends password reset codes without exposing them in API responses.
type AuthMailer interface {
	SendPasswordResetOTP(toEmail, otp string) error
}

// ============================================
// Handler
// ============================================

type AuthHandler struct {
	db         *gorm.DB
	mailer     AuthMailer
	refreshTTL time.Duration
	resetTTL   time.Duration
}

func NewAuthHandler(db *gorm.DB, mailer AuthMailer) (*AuthHandler, error) {
	if db == nil || mailer == nil {
		return nil, errors.New("auth database and mailer are required")
	}
	// Fail at startup rather than issuing a successful response without valid JWT configuration.
	if _, err := pkg.GenerateAccessToken(1, userTypePassenger); err != nil {
		return nil, err
	}
	days := 30
	if v := os.Getenv("JWT_REFRESH_EXPIRATION_DAYS"); v != "" {
		d, err := strconv.Atoi(v)
		if err != nil || d <= 0 {
			return nil, errors.New("invalid JWT_REFRESH_EXPIRATION_DAYS")
		}
		days = d
	}
	return &AuthHandler{
		db:         db,
		mailer:     mailer,
		refreshTTL: time.Duration(days) * 24 * time.Hour,
		resetTTL:   10 * time.Minute,
	}, nil
}

// ---------- response helpers ----------

func authOK(c *gin.Context, status int, message string, data any) {
	body := gin.H{"success": true, "message": message}
	if data != nil {
		body["data"] = data
	}
	c.JSON(status, body)
}

func authFail(c *gin.Context, err error) {
	var ae *authError
	if errors.As(err, &ae) {
		c.JSON(ae.Status, gin.H{"success": false, "code": ae.Code, "message": ae.Message})
		return
	}
	c.JSON(http.StatusInternalServerError, gin.H{
		"success": false, "code": "internal_error", "message": "Something went wrong",
	})
}

func authBind(c *gin.Context, req any) bool {
	if err := c.ShouldBindJSON(req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{
			"success": false,
			"code":    "validation_error",
			"message": "Invalid request body",
			"details": err.Error(),
		})
		return false
	}
	return true
}

// authIdentity returns the authenticated user set by middleware.AuthMiddleware.
func authIdentity(c *gin.Context) (userType string, userID int, good bool) {
	userTypeValue, okT := c.Get("user_type")
	userIDValue, okI := c.Get("user_id")
	userType, validType := userTypeValue.(string)
	userID, validID := userIDValue.(int)
	if !okT || !okI || !validType || !validID || userID <= 0 ||
		(userType != userTypePassenger && userType != userTypeStaff) {
		c.JSON(http.StatusUnauthorized, gin.H{
			"success": false, "code": "unauthenticated", "message": "Unauthorized",
		})
		return "", 0, false
	}
	return userType, userID, true
}

// ============================================
// 1. POST /register  (passenger only)
// ============================================

// @Summary Register Passenger
// @Description Access: Public.
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authRegisterReq true "Request body"
// @Success 201 {object} handlers.SwaggerAuthResponse{data=authResponse} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/register [post]
func (h *AuthHandler) RegisterPassenger(c *gin.Context) {
	var req authRegisterReq
	if !authBind(c, &req) {
		return
	}
	if err := authValidatePassword(req.Password); err != nil {
		authFail(c, err)
		return
	}
	if strings.TrimSpace(req.FirstName) == "" || strings.TrimSpace(req.LastName) == "" {
		authFail(c, newAuthErr(400, "validation_error", "First name and last name are required"))
		return
	}
	hash, err := pkg.HashPassword(req.Password)
	if err != nil {
		authFail(c, authInternal(err))
		return
	}

	p := models.Passenger{
		FirstName:    strings.TrimSpace(req.FirstName),
		LastName:     strings.TrimSpace(req.LastName),
		Email:        authNormalizeEmail(req.Email),
		PasswordHash: &hash,
		PhoneNumber:  req.PhoneNumber,
		Nationality:  req.Nationality,
		AuthProvider: models.AuthProvider("local"),
		Status:       models.AccountStatus(authStatusActive),
	}
	if req.Gender != nil {
		g := models.Gender(*req.Gender)
		p.Gender = &g
	}
	if req.DateOfBirth != nil && *req.DateOfBirth != "" {
		dob, err := time.Parse("2006-01-02", *req.DateOfBirth)
		if err != nil {
			authFail(c, newAuthErr(400, "validation_error", "Invalid date of birth format. Use YYYY-MM-DD"))
			return
		}
		p.DateOfBirth = &dob
	}

	var tokens *authTokenPair
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(&p).Error; err != nil {
			return err
		}
		t, err := h.issueTokens(tx, authPassengerIdentity(&p))
		if err != nil {
			return err
		}
		tokens = t
		return nil
	})
	if err != nil {
		if authIsUniqueViolation(err) {
			authFail(c, errAuthEmailTaken)
			return
		}
		authFail(c, authInternal(err))
		return
	}

	authOK(c, http.StatusCreated, "Registration successful",
		authResponse{User: authPassengerProf(&p), Tokens: *tokens})
}

// ============================================
// 2. POST /login  (passenger or staff)
// ============================================

// @Summary Login
// @Description Access: Public.
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authLoginReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse{data=authResponse} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/login [post]
func (h *AuthHandler) Login(c *gin.Context) {
	var req authLoginReq
	if !authBind(c, &req) {
		return
	}
	email := authNormalizeEmail(req.Email)

	var res *authResponse
	var err error
	if req.UserType == userTypePassenger {
		res, err = h.loginPassenger(email, req.Password)
	} else {
		res, err = h.loginStaff(email, req.Password)
	}
	if err != nil {
		authFail(c, err)
		return
	}
	authOK(c, http.StatusOK, "Login successful", res)
}

func (h *AuthHandler) loginPassenger(email, password string) (*authResponse, error) {
	var p models.Passenger
	err := h.db.Where("email = ?", email).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		authFakeCheckPassword(password)
		return nil, errAuthInvalidCreds
	}
	if err != nil {
		return nil, authInternal(err)
	}
	// Social-login accounts have no password.
	if p.PasswordHash == nil || p.AuthProvider != models.AuthProviderLocal {
		authFakeCheckPassword(password)
		return nil, errAuthInvalidCreds
	}
	if pkg.CheckPassword(password, *p.PasswordHash) != nil {
		return nil, errAuthInvalidCreds
	}
	if string(p.Status) != authStatusActive {
		return nil, errAuthAccountDisabled
	}

	now := time.Now()
	if err := h.db.Model(&models.Passenger{}).Where("passenger_id = ?", p.PassengerID).Update("last_login_at", now).Error; err != nil {
		return nil, authInternal(err)
	}
	p.LastLoginAt = &now

	tokens, err := h.issueTokens(h.db, authPassengerIdentity(&p))
	if err != nil {
		return nil, authInternal(err)
	}
	return &authResponse{User: authPassengerProf(&p), Tokens: *tokens}, nil
}

func (h *AuthHandler) loginStaff(email, password string) (*authResponse, error) {
	var st models.Staff
	err := h.db.Where("email = ?", email).First(&st).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		authFakeCheckPassword(password)
		return nil, errAuthInvalidCreds
	}
	if err != nil {
		return nil, authInternal(err)
	}
	if pkg.CheckPassword(password, st.PasswordHash) != nil {
		return nil, errAuthInvalidCreds
	}
	if string(st.Status) != authStatusActive {
		return nil, errAuthAccountDisabled
	}

	role, err := h.roleName(st.RoleID)
	if err != nil {
		return nil, err
	}

	profile, err := h.staffProfile(&st, role)
	if err != nil {
		return nil, err
	}
	var tokens *authTokenPair
	err = h.db.Transaction(func(tx *gorm.DB) error {
		var current models.Staff
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, "staff_id = ?", st.StaffID).Error; err != nil {
			return err
		}
		if current.Status != models.AccountStatusActive {
			return errAuthAccountDisabled
		}
		if current.PasswordHash != st.PasswordHash {
			return errAuthInvalidCreds
		}
		if err := tx.Model(&current).Update("last_login_at", time.Now()).Error; err != nil {
			return err
		}
		var err error
		tokens, err = h.issueTokens(tx, authStaffIdentity(&current, role))
		return err
	})
	if err != nil {
		return nil, authWrap(err)
	}
	return &authResponse{User: profile, Tokens: *tokens}, nil
}

// ============================================
// 3. POST /refresh  (rotation + reuse detection)
// ============================================

// @Summary Refresh Token
// @Description Access: Public.
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authRefreshReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse{data=authTokenPair} "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/refresh [post]
func (h *AuthHandler) RefreshToken(c *gin.Context) {
	var req authRefreshReq
	if !authBind(c, &req) {
		return
	}

	var rt models.RefreshToken
	if err := h.db.Where("token_hash = ?", hashOpaqueToken(req.RefreshToken)).First(&rt).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			authFail(c, errAuthInvalidRefresh)
			return
		}
		authFail(c, authInternal(err))
		return
	}

	userType, userID := authRefreshOwner(&rt)
	if userID <= 0 {
		authFail(c, errAuthInvalidRefresh)
		return
	}

	// A revoked token used again was probably stolen: revoke every session of this user.
	if rt.RevokedAt != nil {
		if err := h.revokeAll(h.db, userType, userID); err != nil {
			authFail(c, authInternal(err))
			return
		}
		authFail(c, errAuthInvalidRefresh)
		return
	}
	if time.Now().After(rt.ExpiresAt) {
		authFail(c, errAuthInvalidRefresh)
		return
	}

	id, err := h.loadIdentity(userType, userID)
	if err != nil {
		authFail(c, err)
		return
	}

	var tokens *authTokenPair
	err = h.db.Transaction(func(tx *gorm.DB) error {
		if userType == userTypeStaff {
			// Serialize token issuance with administrative suspension and password resets.
			var staff models.Staff
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&staff, "staff_id = ?", userID).Error; err != nil {
				if errors.Is(err, gorm.ErrRecordNotFound) {
					return errAuthInvalidRefresh
				}
				return err
			}
			if staff.Status != models.AccountStatusActive {
				return errAuthAccountDisabled
			}
			id.AuthVersion = staff.AuthVersion
		}
		res := tx.Model(&models.RefreshToken{}).
			Where("token_id = ? AND revoked_at IS NULL AND expires_at > ?", rt.TokenID, time.Now()).
			Update("revoked_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 { // used concurrently
			return errAuthInvalidRefresh
		}
		t, err := h.issueTokens(tx, id)
		if err != nil {
			return err
		}
		tokens = t
		return nil
	})
	if err != nil {
		authFail(c, authWrap(err))
		return
	}
	authOK(c, http.StatusOK, "Token refreshed", tokens)
}

func authRefreshOwner(rt *models.RefreshToken) (string, int) {
	if rt.PassengerID != nil && rt.StaffID == nil {
		return userTypePassenger, *rt.PassengerID
	}
	if rt.StaffID != nil && rt.PassengerID == nil {
		return userTypeStaff, *rt.StaffID
	}
	return "", 0
}

// ============================================
// 4. POST /logout  (auth)
// ============================================

// Idempotent: an unknown or already revoked token is not an error.
// @Summary Logout
// @Description Access: Authenticated.
// @Security BearerAuth
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authRefreshReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/logout [post]
func (h *AuthHandler) Logout(c *gin.Context) {
	userType, userID, good := authIdentity(c)
	if !good {
		return
	}
	var req authRefreshReq
	if !authBind(c, &req) {
		return
	}

	err := h.db.Model(&models.RefreshToken{}).
		Where("token_hash = ? AND "+authOwnerColumn(userType)+" = ? AND revoked_at IS NULL",
			hashOpaqueToken(req.RefreshToken), userID).
		Update("revoked_at", time.Now()).Error
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	authOK(c, http.StatusOK, "Logged out successfully", nil)
}

// ============================================
// 5. GET /me  (auth)
// ============================================

// @Summary Get Profile
// @Description Access: Authenticated.
// @Security BearerAuth
// @Tags Authentication
// @Produce json
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Router /api/v1/me [get]
func (h *AuthHandler) GetProfile(c *gin.Context) {
	userType, userID, good := authIdentity(c)
	if !good {
		return
	}
	profile, err := h.loadProfile(userType, userID)
	if err != nil {
		authFail(c, err)
		return
	}
	authOK(c, http.StatusOK, "Profile retrieved", profile)
}

func (h *AuthHandler) loadProfile(userType string, userID int) (any, error) {
	switch userType {
	case userTypePassenger:
		var p models.Passenger
		if err := h.db.Where("passenger_id = ?", userID).First(&p).Error; err != nil {
			return nil, authNotFoundOrInternal(err)
		}
		return authPassengerProf(&p), nil

	case userTypeStaff:
		var st models.Staff
		if err := h.db.Where("staff_id = ?", userID).First(&st).Error; err != nil {
			return nil, authNotFoundOrInternal(err)
		}
		role, err := h.roleName(st.RoleID)
		if err != nil {
			return nil, err
		}
		return h.staffProfile(&st, role)
	}
	return nil, newAuthErr(400, "invalid_user_type", "Invalid user type")
}

// ============================================
// 6. PUT /me  (auth)
// ============================================

// @Summary Update Profile
// @Description Access: Authenticated.
// @Security BearerAuth
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authUpdateProfileReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/me [put]
func (h *AuthHandler) UpdateProfile(c *gin.Context) {
	userType, userID, good := authIdentity(c)
	if !good {
		return
	}
	var req authUpdateProfileReq
	if !authBind(c, &req) {
		return
	}
	if strings.TrimSpace(req.FirstName) == "" || strings.TrimSpace(req.LastName) == "" {
		authFail(c, newAuthErr(400, "validation_error", "First name and last name are required"))
		return
	}

	updates := map[string]any{
		"first_name": strings.TrimSpace(req.FirstName),
		"last_name":  strings.TrimSpace(req.LastName),
	}
	if req.PhoneNumber != nil {
		updates["phone_number"] = *req.PhoneNumber
	}

	switch userType {
	case userTypePassenger:
		if req.Gender != nil {
			updates["gender"] = *req.Gender
		}
		if req.Nationality != nil {
			updates["nationality"] = *req.Nationality
		}
		if req.DateOfBirth != nil && *req.DateOfBirth != "" {
			dob, err := time.Parse("2006-01-02", *req.DateOfBirth)
			if err != nil {
				authFail(c, newAuthErr(400, "validation_error", "Invalid date of birth format. Use YYYY-MM-DD"))
				return
			}
			updates["date_of_birth"] = dob
		}
		if req.ProfileImage != nil {
			updates["profile_image"] = *req.ProfileImage
		}
		if err := h.db.Model(&models.Passenger{}).Where("passenger_id = ?", userID).Updates(updates).Error; err != nil {
			authFail(c, authInternal(err))
			return
		}

	case userTypeStaff:
		if req.Gender != nil || req.Nationality != nil || req.DateOfBirth != nil || req.ProfileImage != nil {
			authFail(c, newAuthErr(400, "field_not_allowed",
				"Staff can only update first_name, last_name and phone_number"))
			return
		}
		if err := h.db.Model(&models.Staff{}).Where("staff_id = ?", userID).Updates(updates).Error; err != nil {
			authFail(c, authInternal(err))
			return
		}

	default:
		authFail(c, newAuthErr(400, "invalid_user_type", "Invalid user type"))
		return
	}

	profile, err := h.loadProfile(userType, userID)
	if err != nil {
		authFail(c, err)
		return
	}
	authOK(c, http.StatusOK, "Profile updated", profile)
}

// ============================================
// 7. PATCH /change-password  (auth)
// ============================================

// @Summary Change Password
// @Description Access: Authenticated.
// @Security BearerAuth
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authChangePasswordReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/change-password [patch]
func (h *AuthHandler) ChangePassword(c *gin.Context) {
	userType, userID, good := authIdentity(c)
	if !good {
		return
	}
	var req authChangePasswordReq
	if !authBind(c, &req) {
		return
	}
	if err := authValidatePassword(req.NewPassword); err != nil {
		authFail(c, err)
		return
	}

	var currentHash string
	switch userType {
	case userTypePassenger:
		var p models.Passenger
		if err := h.db.Where("passenger_id = ?", userID).First(&p).Error; err != nil {
			authFail(c, authNotFoundOrInternal(err))
			return
		}
		if p.PasswordHash == nil || p.AuthProvider != models.AuthProviderLocal {
			authFail(c, newAuthErr(400, "password_not_set",
				"This account signs in with a social provider and has no password."))
			return
		}
		currentHash = *p.PasswordHash
	case userTypeStaff:
		var st models.Staff
		if err := h.db.Where("staff_id = ?", userID).First(&st).Error; err != nil {
			authFail(c, authNotFoundOrInternal(err))
			return
		}
		currentHash = st.PasswordHash
	default:
		authFail(c, newAuthErr(400, "invalid_user_type", "Invalid user type"))
		return
	}

	if pkg.CheckPassword(req.CurrentPassword, currentHash) != nil {
		authFail(c, newAuthErr(400, "current_password_incorrect", "Current password is incorrect"))
		return
	}
	if pkg.CheckPassword(req.NewPassword, currentHash) == nil {
		authFail(c, newAuthErr(400, "password_unchanged", "New password must be different from the current one"))
		return
	}

	newHash, err := pkg.HashPassword(req.NewPassword)
	if err != nil {
		authFail(c, authInternal(err))
		return
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockResetAccount(tx, userType, userID); err != nil {
			return err
		}
		var count int64
		table := "staff"
		if userType == userTypePassenger {
			table = "passenger"
		}
		if err := tx.Table(table).Where(authOwnerColumn(userType)+" = ? AND password_hash = ?", userID, currentHash).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return newAuthErr(400, "current_password_incorrect", "Current password is incorrect")
		}
		if err := h.setPassword(tx, userType, userID, newHash); err != nil {
			return err
		}
		if err := h.invalidateResetTokens(tx, userType, userID); err != nil {
			return err
		}
		if err := invalidateResetOTPs(tx, userType, userID); err != nil {
			return err
		}
		return h.revokeAll(tx, userType, userID) // force re-login on every device
	})
	if err != nil {
		authFail(c, authWrap(err))
		return
	}
	authOK(c, http.StatusOK, "Password changed. Please log in again.", nil)
}

// ============================================
// 8. POST /forgot-password
// ============================================

// Always returns the same response so emails cannot be enumerated.
// @Summary Forgot Password
// @Description Request a six-digit email OTP. The response is generic and requests are limited to one per account per 60 seconds.
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authForgotReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/forgot-password [post]
func (h *AuthHandler) ForgotPassword(c *gin.Context) {
	h.requestResetOTP(c)
}

// ============================================
// 9. POST /reset-password
// ============================================

// @Summary Reset Password
// @Description Reset using the single-use token returned by OTP verification.
// @Tags Authentication
// @Produce json
// @Accept json
// @Param request body handlers.authResetReq true "Request body"
// @Success 200 {object} handlers.SwaggerAuthResponse "Success"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid request"
// @Router /api/v1/reset-password [post]
func (h *AuthHandler) ResetPassword(c *gin.Context) {
	var req authResetReq
	if !authBind(c, &req) {
		return
	}
	if err := authValidatePassword(req.NewPassword); err != nil {
		authFail(c, err)
		return
	}

	var rt models.PasswordResetToken
	err := h.db.Where("token_hash = ?", hashOpaqueToken(req.ResetToken)).First(&rt).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		authFail(c, errAuthInvalidReset)
		return
	}
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	if rt.UsedAt != nil || time.Now().After(rt.ExpiresAt) {
		authFail(c, errAuthInvalidReset)
		return
	}

	var userType string
	var userID int
	switch {
	case rt.PassengerID != nil && rt.StaffID == nil:
		userType, userID = userTypePassenger, *rt.PassengerID
	case rt.StaffID != nil && rt.PassengerID == nil:
		userType, userID = userTypeStaff, *rt.StaffID
	default:
		authFail(c, errAuthInvalidReset)
		return
	}

	newHash, err := pkg.HashPassword(req.NewPassword)
	if err != nil {
		authFail(c, authInternal(err))
		return
	}

	err = h.db.Transaction(func(tx *gorm.DB) error {
		if err := lockResetAccount(tx, userType, userID); err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return errAuthInvalidReset
			}
			return err
		}
		table := "staff"
		query := tx.Where(authOwnerColumn(userType)+" = ? AND status = ?", userID, authStatusActive)
		if userType == userTypePassenger {
			table = "passenger"
			query = query.Where("auth_provider = ? AND password_hash IS NOT NULL", models.AuthProviderLocal)
		}
		var count int64
		if err := query.Table(table).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return errAuthInvalidReset
		}
		// Single use: only one request can flip used_at.
		res := tx.Model(&models.PasswordResetToken{}).
			Where("token_id = ? AND used_at IS NULL AND expires_at > ?", rt.TokenID, time.Now()).
			Update("used_at", time.Now())
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			return errAuthInvalidReset
		}
		if err := h.setPassword(tx, userType, userID, newHash); err != nil {
			return err
		}
		if err := h.invalidateResetTokens(tx, userType, userID); err != nil {
			return err
		}
		if err := invalidateResetOTPs(tx, userType, userID); err != nil {
			return err
		}
		return h.revokeAll(tx, userType, userID)
	})
	if err != nil {
		authFail(c, authWrap(err))
		return
	}
	authOK(c, http.StatusOK, "Password reset successful. Please log in.", nil)
}

// activeAccount checks the current account status on every authenticated request.
func (h *AuthHandler) activeAccount(userType string, userID int, authVersion int64) (bool, error) {
	var status string
	var q *gorm.DB
	switch userType {
	case userTypePassenger:
		q = h.db.Table("passenger").Select("status::text").Where("passenger_id = ?", userID)
	case userTypeStaff:
		q = h.db.Table("staff").Select("status::text").Where("staff_id = ? AND auth_version = ?", userID, authVersion)
	default:
		return false, nil
	}
	if err := q.Scan(&status).Error; err != nil {
		return false, err
	}
	return status == authStatusActive, nil
}

// RequireActiveAccount checks the current database status rather than trusting stale JWTs.
func (h *AuthHandler) RequireActiveAccount() gin.HandlerFunc {
	return func(c *gin.Context) {
		userType, userID, ok := authIdentity(c)
		if !ok {
			c.Abort()
			return
		}
		version, ok := c.Get("auth_version")
		authVersion, valid := version.(int64)
		if !ok || !valid {
			authFail(c, newAuthErr(401, "unauthenticated", "Unauthorized"))
			c.Abort()
			return
		}
		active, err := h.activeAccount(userType, userID, authVersion)
		if err != nil {
			authFail(c, authInternal(err))
			c.Abort()
			return
		}
		if !active {
			authFail(c, errAuthAccountDisabled)
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAdmin looks up the current role, so role changes take effect immediately.
func (h *AuthHandler) RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		userType, userID, ok := authIdentity(c)
		if !ok {
			c.Abort()
			return
		}
		if userType != userTypeStaff {
			authFail(c, newAuthErr(403, "forbidden", "Administrator access required"))
			c.Abort()
			return
		}
		var staff models.Staff
		if err := h.db.First(&staff, "staff_id = ?", userID).Error; err != nil {
			authFail(c, authNotFoundOrInternal(err))
			c.Abort()
			return
		}
		role, err := h.roleName(staff.RoleID)
		if err != nil {
			authFail(c, err)
			c.Abort()
			return
		}
		if role != "ADMIN" {
			authFail(c, newAuthErr(403, "forbidden", "Administrator access required"))
			c.Abort()
			return
		}
		c.Next()
	}
}

// ============================================
// Internal helpers
// ============================================

type authIdent struct {
	ID          int
	UserType    string
	Role        string
	RoleID      *int
	AuthVersion int64
}

func authPassengerIdentity(p *models.Passenger) *authIdent {
	return &authIdent{ID: p.PassengerID, UserType: userTypePassenger, Role: rolePassenger}
}

func authStaffIdentity(st *models.Staff, role string) *authIdent {
	rid := st.RoleID
	return &authIdent{ID: st.StaffID, UserType: userTypeStaff, Role: role, RoleID: &rid, AuthVersion: st.AuthVersion}
}

func (h *AuthHandler) issueTokens(tx *gorm.DB, id *authIdent) (*authTokenPair, error) {
	access, err := pkg.GenerateAccessTokenWithVersion(id.ID, id.UserType, id.AuthVersion)
	if err != nil {
		return nil, err
	}
	claims, err := pkg.ValidateAccessToken(access)
	if err != nil {
		return nil, err
	}
	plain, hash, err := generateOpaqueToken()
	if err != nil {
		return nil, err
	}

	uid := id.ID
	rt := models.RefreshToken{
		TokenHash: hash,
		ExpiresAt: time.Now().Add(h.refreshTTL),
	}
	if id.UserType == userTypePassenger {
		rt.PassengerID = &uid
	} else {
		rt.StaffID = &uid
	}
	if err := tx.Create(&rt).Error; err != nil {
		return nil, err
	}

	return &authTokenPair{
		AccessToken:  access,
		RefreshToken: plain,
		TokenType:    "Bearer",
		ExpiresIn:    int(claims.ExpiresAt.Time.Sub(claims.IssuedAt.Time).Seconds()),
	}, nil
}

func (h *AuthHandler) revokeAll(tx *gorm.DB, userType string, userID int) error {
	return tx.Model(&models.RefreshToken{}).
		Where(authOwnerColumn(userType)+" = ? AND revoked_at IS NULL", userID).
		Update("revoked_at", time.Now()).Error
}

func (h *AuthHandler) invalidateResetTokens(tx *gorm.DB, userType string, userID int) error {
	return tx.Model(&models.PasswordResetToken{}).
		Where(authOwnerColumn(userType)+" = ? AND used_at IS NULL", userID).
		Update("used_at", time.Now()).Error
}

func (h *AuthHandler) setPassword(tx *gorm.DB, userType string, userID int, hash string) error {
	if userType == userTypePassenger {
		return tx.Model(&models.Passenger{}).Where("passenger_id = ?", userID).
			Update("password_hash", hash).Error
	}
	return tx.Model(&models.Staff{}).Where("staff_id = ?", userID).
		Update("password_hash", hash).Error
}

func (h *AuthHandler) loadIdentity(userType string, userID int) (*authIdent, error) {
	switch userType {
	case userTypePassenger:
		var p models.Passenger
		if err := h.db.Where("passenger_id = ?", userID).First(&p).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errAuthInvalidRefresh
			}
			return nil, authInternal(err)
		}
		if string(p.Status) != authStatusActive {
			return nil, errAuthAccountDisabled
		}
		return authPassengerIdentity(&p), nil

	case userTypeStaff:
		var st models.Staff
		if err := h.db.Where("staff_id = ?", userID).First(&st).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return nil, errAuthInvalidRefresh
			}
			return nil, authInternal(err)
		}
		if string(st.Status) != authStatusActive {
			return nil, errAuthAccountDisabled
		}
		role, err := h.roleName(st.RoleID)
		if err != nil {
			return nil, err
		}
		return authStaffIdentity(&st, role), nil
	}
	return nil, errAuthInvalidRefresh
}

func (h *AuthHandler) roleName(roleID int) (string, error) {
	var r models.Role
	if err := h.db.Where("role_id = ?", roleID).First(&r).Error; err != nil {
		return "", authInternal(err)
	}
	role := strings.ToUpper(strings.TrimSpace(r.RoleName))
	if role != "STAFF" && role != roleDriver && role != "ADMIN" {
		return "", newAuthErr(403, "invalid_role", "Account role is not valid")
	}
	return role, nil
}

func (h *AuthHandler) staffProfile(st *models.Staff, role string) (*authStaffProfile, error) {
	prof := &authStaffProfile{
		UserType:    userTypeStaff,
		Role:        role,
		StaffID:     st.StaffID,
		FirstName:   st.FirstName,
		LastName:    st.LastName,
		Email:       st.Email,
		PhoneNumber: st.PhoneNumber,
	}
	if role == roleDriver {
		var d models.Driver
		err := h.db.Where("staff_id = ?", st.StaffID).First(&d).Error
		if err == nil {
			prof.Driver = &authDriverInfo{
				LicenseNumber: d.LicenseNumber,
				LicenseExpiry: d.LicenseExpiry.Format("2006-01-02"),
				Status:        string(d.Status),
				RatingAvg:     d.RatingAvg,
			}
		} else if !errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, authInternal(err)
		}
	}
	return prof, nil
}

func authPassengerProf(p *models.Passenger) *authPassengerProfile {
	var gender *string
	if p.Gender != nil {
		g := string(*p.Gender)
		gender = &g
	}
	return &authPassengerProfile{
		UserType:     userTypePassenger,
		Role:         rolePassenger,
		PassengerID:  p.PassengerID,
		FirstName:    p.FirstName,
		LastName:     p.LastName,
		Email:        p.Email,
		PhoneNumber:  p.PhoneNumber,
		Gender:       gender,
		Nationality:  p.Nationality,
		ProfileImage: p.ProfileImage,
		AuthProvider: string(p.AuthProvider),
		CreatedAt:    p.CreatedAt,
	}
}

func authOwnerColumn(userType string) string {
	if userType == userTypePassenger {
		return "passenger_id"
	}
	return "staff_id"
}

func authNormalizeEmail(e string) string {
	return strings.ToLower(strings.TrimSpace(e))
}

func authValidatePassword(pw string) error {
	if len(pw) < 8 {
		return newAuthErr(400, "weak_password", "Password must be at least 8 characters")
	}
	if len(pw) > 72 {
		return newAuthErr(400, "weak_password", "Password must not exceed 72 bytes")
	}
	return nil
}

func authNotFoundOrInternal(err error) error {
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return newAuthErr(404, "not_found", "Account not found")
	}
	return authInternal(err)
}

func authIsUniqueViolation(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "23505") || strings.Contains(msg, "duplicate key")
}
