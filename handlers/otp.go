package handlers

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"math/big"
	"net/http"
	"os"
	"time"

	"transport_api/models"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const resetOTPLifetime = 5 * time.Minute
const resetOTPMaxAttempts = 5

type verifyResetOTPRequest struct {
	Email    string `json:"email" binding:"required,email,max=255"`
	UserType string `json:"user_type" binding:"required,oneof=passenger staff"`
	OTP      string `json:"otp" binding:"required,len=6,numeric"`
}

func resetOTPHash(purpose, userType, email, otp string) string {
	mac := hmac.New(sha256.New, []byte(os.Getenv("JWT_SECRET")))
	mac.Write([]byte(purpose + "\x00" + userType + "\x00" + email + "\x00" + otp))
	return hex.EncodeToString(mac.Sum(nil))
}

func generateResetOTP() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

// Lock the account before changing OTPs or reset tokens to serialize concurrent requests.
func lockResetAccount(tx *gorm.DB, userType string, userID int) error {
	if userType == userTypePassenger {
		var passenger models.Passenger
		return tx.Select("passenger_id").Clauses(clause.Locking{Strength: "UPDATE"}).
			First(&passenger, "passenger_id = ?", userID).Error
	}
	var staff models.Staff
	return tx.Select("staff_id").Clauses(clause.Locking{Strength: "UPDATE"}).
		First(&staff, "staff_id = ?", userID).Error
}

func findResetAccount(tx *gorm.DB, userType, email string) (int, error) {
	if userType == userTypePassenger {
		var passenger models.Passenger
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("email = ?", email).First(&passenger).Error; err != nil {
			return 0, err
		}
		if passenger.Status != models.AccountStatusActive || passenger.PasswordHash == nil || passenger.AuthProvider != models.AuthProviderLocal {
			return 0, gorm.ErrRecordNotFound
		}
		return passenger.PassengerID, nil
	}
	var staff models.Staff
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("email = ?", email).First(&staff).Error; err != nil {
		return 0, err
	}
	if staff.Status != models.AccountStatusActive {
		return 0, gorm.ErrRecordNotFound
	}
	return staff.StaffID, nil
}

func invalidateResetOTPs(tx *gorm.DB, userType string, userID int) error {
	return tx.Model(&models.PasswordResetOTP{}).
		Where(authOwnerColumn(userType)+" = ? AND verified_at IS NULL AND invalidated_at IS NULL", userID).
		Update("invalidated_at", time.Now()).Error
}

func (h *AuthHandler) requestResetOTP(c *gin.Context) {
	var req authForgotReq
	if !authBind(c, &req) {
		return
	}
	email := authNormalizeEmail(req.Email)
	code, err := generateResetOTP()
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	send := false
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		// Rate-limit every email, including unknown accounts, without storing it in plaintext.
		key := resetOTPHash("request", req.UserType, email, "")
		var accepted int
		result := tx.Raw(`INSERT INTO password_reset_otp_requests (request_key, last_requested_at)
			VALUES (?, CURRENT_TIMESTAMP)
			ON CONFLICT (request_key) DO UPDATE SET last_requested_at = CURRENT_TIMESTAMP
			WHERE password_reset_otp_requests.last_requested_at <= CURRENT_TIMESTAMP - INTERVAL '60 seconds'
			RETURNING 1`, key).Scan(&accepted)
		if result.Error != nil {
			return result.Error
		}
		if accepted == 0 {
			return nil
		}
		id, err := findResetAccount(tx, req.UserType, email)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := invalidateResetOTPs(tx, req.UserType, id); err != nil {
			return err
		}
		if err := h.invalidateResetTokens(tx, req.UserType, id); err != nil {
			return err
		}
		otp := models.PasswordResetOTP{OTPHash: resetOTPHash("otp", req.UserType, email, code), ExpiresAt: time.Now().Add(resetOTPLifetime)}
		if req.UserType == userTypePassenger {
			otp.PassengerID = &id
		} else {
			otp.StaffID = &id
		}
		if err := tx.Create(&otp).Error; err != nil {
			return err
		}
		send = true
		return nil
	})
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	if send {
		// Email delivery is asynchronous so responses do not disclose account existence.
		go func() {
			if err := h.mailer.SendPasswordResetOTP(email, code); err != nil {
				log.Printf("auth: failed to send reset email: %v", err)
			}
		}()
	}
	authOK(c, http.StatusOK, "If the account is eligible, reset instructions will be sent", nil)
}

// VerifyResetOTP exchanges a valid, unused code for a single-use reset token.
// @Summary Verify password reset OTP
// @Description Verify the emailed six-digit code and receive a temporary reset token.
// @Tags Authentication
// @Accept json
// @Produce json
// @Param request body handlers.verifyResetOTPRequest true "Email, user type, and six-digit OTP"
// @Success 200 {object} handlers.SwaggerAuthResponse{data=handlers.verifyResetOTPResponse} "Verified"
// @Failure 400 {object} handlers.SwaggerErrorResponse "Invalid or expired OTP"
// @Router /api/v1/verify-reset-otp [post]
func (h *AuthHandler) VerifyResetOTP(c *gin.Context) {
	var req verifyResetOTPRequest
	if !authBind(c, &req) {
		return
	}
	email := authNormalizeEmail(req.Email)
	resetToken, tokenHash, err := generateOpaqueToken()
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	valid := false
	err = h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		id, err := findResetAccount(tx, req.UserType, email)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		var otp models.PasswordResetOTP
		err = tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(authOwnerColumn(req.UserType)+" = ? AND verified_at IS NULL AND invalidated_at IS NULL", id).
			Order("created_at DESC, id DESC").First(&otp).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		now := time.Now()
		if !otp.ExpiresAt.After(now) || otp.Attempts >= resetOTPMaxAttempts {
			return nil
		}
		expected := resetOTPHash("otp", req.UserType, email, req.OTP)
		if !hmac.Equal([]byte(otp.OTPHash), []byte(expected)) {
			// Commit failed attempts; returning an error here would roll them back.
			return tx.Model(&otp).Update("attempts", otp.Attempts+1).Error
		}
		if err := tx.Model(&otp).Update("verified_at", now).Error; err != nil {
			return err
		}
		if err := h.invalidateResetTokens(tx, req.UserType, id); err != nil {
			return err
		}
		token := models.PasswordResetToken{TokenHash: tokenHash, ExpiresAt: now.Add(h.resetTTL)}
		if req.UserType == userTypePassenger {
			token.PassengerID = &id
		} else {
			token.StaffID = &id
		}
		if err := tx.Create(&token).Error; err != nil {
			return err
		}
		valid = true
		return nil
	})
	if err != nil {
		authFail(c, authInternal(err))
		return
	}
	if !valid {
		authFail(c, newAuthErr(http.StatusBadRequest, "invalid_otp", "Invalid or expired verification code"))
		return
	}
	authOK(c, http.StatusOK, "Verification successful", verifyResetOTPResponse{ResetToken: resetToken, ExpiresIn: int(h.resetTTL.Seconds())})
}

type verifyResetOTPResponse struct {
	ResetToken string `json:"reset_token"`
	ExpiresIn  int    `json:"expires_in"`
}
