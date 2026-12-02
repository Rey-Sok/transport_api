package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// GetPaymentMethods lists methods enabled by the operator.
// @Summary Get Payment Methods
// @Description Access: Authenticated.
// @Security BearerAuth
// @Tags Payments
// @Produce json
// @Success 200 {object} pkg.Response{data=[]models.PaymentMethod} "Success"
// @Failure 401 {object} handlers.SwaggerErrorResponse "Authentication required"
// @Failure 403 {object} handlers.SwaggerErrorResponse "Access denied"
// @Router /api/v1/payment-methods [get]
func GetPaymentMethods(c *gin.Context) {
	var methods []models.PaymentMethod
	if err := config.DB.WithContext(c.Request.Context()).Where("is_active = ?", true).
		Order("name ASC, payment_method_id ASC").Find(&methods).Error; err != nil {
		bookingError(c, err)
		return
	}
	if methods == nil {
		methods = []models.PaymentMethod{}
	}
	pkg.OK(c, methods)
}

type PayWayHandler struct {
	db     *gorm.DB
	config config.PayWayConfig
	client *http.Client
	ready  bool
}

// NewPayWayHandler leaves the other APIs available if PayWay is not configured.
func NewPayWayHandler(db *gorm.DB) *PayWayHandler {
	h := &PayWayHandler{db: db, client: &http.Client{
		Timeout:       15 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
	if err := config.LoadPayWayConfig(); err != nil {
		log.Printf("PayWay disabled: %v", err)
		return h
	}
	h.config = config.PayWay
	h.ready = true
	if strings.HasPrefix(h.config.CallbackURL, "http://localhost") {
		log.Print("PayWay callback is localhost and cannot be reached by ABA")
	}
	return h
}

func (h *PayWayHandler) available(c *gin.Context) bool {
	if !h.ready {
		pkg.Fail(c, http.StatusServiceUnavailable, "PAYWAY_UNAVAILABLE", "PayWay is not configured")
		return false
	}
	return true
}

func paywayHash(key, value string) string {
	mac := hmac.New(sha512.New, []byte(key))
	_, _ = mac.Write([]byte(value))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func (h *PayWayHandler) endpoint(name string) string {
	u, _ := url.Parse(h.config.APIURL)
	u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "purchase") + name
	return u.String()
}

func (h *PayWayHandler) post(c *gin.Context, endpoint string, request, response any) error {
	body, err := json.Marshal(request)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, h.endpoint(endpoint), bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := h.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("PayWay returned HTTP %d", res.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
	if err != nil {
		return err
	}
	return json.Unmarshal(data, response)
}

type paywayStatus struct {
	Code   json.RawMessage `json:"code"`
	TranID string          `json:"tran_id"`
}

func (s paywayStatus) code() string {
	var value string
	if json.Unmarshal(s.Code, &value) == nil {
		return value
	}
	return string(s.Code)
}

type paywayQRResponse struct {
	QRString string           `json:"qrString"`
	QRImage  string           `json:"qrImage"`
	Deeplink string           `json:"abapay_deeplink"`
	Amount   *decimal.Decimal `json:"amount"`
	Currency string           `json:"currency"`
	Status   paywayStatus     `json:"status"`
}

type paywayCheckResponse struct {
	Data *struct {
		Status         string           `json:"payment_status"`
		StatusCode     *int             `json:"payment_status_code"`
		OriginalAmount *decimal.Decimal `json:"original_amount"`
		TotalAmount    *decimal.Decimal `json:"total_amount"`
		PaymentAmount  *decimal.Decimal `json:"payment_amount"`
		RefundAmount   *decimal.Decimal `json:"refund_amount"`
		Currency       string           `json:"payment_currency"`
		Approval       string           `json:"apv"`
	} `json:"data"`
	Status paywayStatus `json:"status"`
}

type paymentResult struct {
	TransactionRef string               `json:"transaction_ref"`
	Amount         string               `json:"amount"`
	Currency       string               `json:"currency"`
	PaymentStatus  models.PaymentStatus `json:"payment_status"`
	PaidAt         *time.Time           `json:"paid_at"`
}

type paymentQRResult struct {
	Payment  paymentResult `json:"payment"`
	QRString string        `json:"qr_string"`
	QRImage  *string       `json:"qr_image"`
	Deeplink *string       `json:"abapay_deeplink"`
}

func paymentView(p models.Payment) paymentResult {
	return paymentResult{p.TransactionRef, p.Amount.StringFixed(2), p.Currency, p.PaymentStatus, p.PaidAt}
}

func paymentFailure(c *gin.Context, err error) {
	var ae *authError
	if errors.As(err, &ae) {
		pkg.Fail(c, ae.Status, ae.Code, ae.Message)
		return
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		pkg.Fail(c, http.StatusNotFound, "NOT_FOUND", "Payment or booking not found")
		return
	}
	log.Printf("payment: %v", err)
	pkg.Fail(c, http.StatusInternalServerError, "PAYMENT_ERROR", "Payment operation failed")
}

// GeneratePaymentQR creates one durable payment intent before contacting ABA.
// @Summary Generate ABA KHQR
// @Description Passenger only. The booking must have at least three minutes remaining.
// @Security BearerAuth
// @Tags Payments
// @Accept json
// @Produce json
// @Param request body handlers.generateQRRequest true "Booking"
// @Success 200 {object} pkg.Response{data=handlers.paymentQRResult}
// @Router /api/v1/payments/gen_qr [post]
func (h *PayWayHandler) GeneratePaymentQR(c *gin.Context) {
	passengerID, ok := holdPassengerID(c)
	if !ok || !h.available(c) {
		return
	}
	var req generateQRRequest
	if c.ShouldBindJSON(&req) != nil || req.BookingID <= 0 {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", "booking_id must be positive")
		return
	}
	var random [10]byte
	if _, err := rand.Read(random[:]); err != nil {
		paymentFailure(c, err)
		return
	}
	ref := strings.ToUpper(hex.EncodeToString(random[:]))
	var payment models.Payment
	var lifetime int
	existing := false
	err := h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var reference models.Booking
		if err := tx.Select("booking_id", "trip_id", "passenger_id").First(&reference, "booking_id = ? AND passenger_id = ?", req.BookingID, passengerID).Error; err != nil {
			return err
		}
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", reference.TripID).Error; err != nil {
			return err
		}
		var booking models.Booking
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&booking, "booking_id = ? AND passenger_id = ?", req.BookingID, passengerID).Error; err != nil {
			return err
		}
		if booking.BookingStatus != models.BookingStatusPending || trip.Status != models.TripStatusScheduled {
			return newAuthErr(http.StatusConflict, "BOOKING_NOT_PAYABLE", "Booking is not payable")
		}
		result := tx.Where("booking_id = ?", req.BookingID).Order("payment_id DESC").First(&payment)
		if result.Error == nil {
			if booking.ExpiresAt == nil || !booking.ExpiresAt.After(time.Now()) || !trip.DepartureDatetime.After(time.Now()) {
				return newAuthErr(http.StatusConflict, "BOOKING_EXPIRED", "Booking has expired; verify the existing payment")
			}
			existing = true
			return nil
		}
		if !errors.Is(result.Error, gorm.ErrRecordNotFound) {
			return result.Error
		}
		now := time.Now()
		if booking.ExpiresAt == nil {
			return newAuthErr(http.StatusConflict, "BOOKING_NOT_PAYABLE", "Booking has no expiry")
		}
		deadline := *booking.ExpiresAt
		if trip.DepartureDatetime.Before(deadline) {
			deadline = trip.DepartureDatetime
		}
		lifetime = int(deadline.Sub(now) / time.Minute)
		if lifetime < 3 {
			return newAuthErr(http.StatusConflict, "BOOKING_EXPIRING", "At least three minutes must remain to generate a QR")
		}
		var amount decimal.Decimal
		if err := tx.Raw("SELECT total_amount FROM booking WHERE booking_id = ?", booking.BookingID).Row().Scan(&amount); err != nil {
			return err
		}
		if amount.LessThan(decimal.RequireFromString("0.01")) {
			return newAuthErr(http.StatusConflict, "INVALID_AMOUNT", "Booking amount must be at least USD 0.01")
		}
		var method models.PaymentMethod
		if err := tx.Where("code = ? AND is_active = ?", "ABA_KHQR", true).First(&method).Error; err != nil {
			return err
		}
		payment = models.Payment{BookingID: int64(booking.BookingID), PaymentMethodID: int64(method.PaymentMethodID),
			Amount: amount, Currency: "USD", PaymentStatus: models.PaymentPending, TransactionRef: ref}
		return tx.Create(&payment).Error
	})
	if err != nil {
		paymentFailure(c, err)
		return
	}
	if existing {
		if payment.PaymentStatus != models.PaymentPending || payment.QRString == nil {
			paymentUncertain(c, payment.TransactionRef)
			return
		}
		pkg.OK(c, gin.H{"payment": paymentView(payment), "qr_string": *payment.QRString, "qr_image": payment.QRImage, "abapay_deeplink": payment.QRDeeplink})
		return
	}
	body := h.qrRequest(payment, lifetime, time.Now())
	var qr paywayQRResponse
	if err := h.post(c, "generate-qr", body, &qr); err != nil {
		log.Printf("PayWay QR request failed for %s: %v", ref, err)
		paymentUncertain(c, ref)
		return
	}
	if qr.Status.code() != "0" || qr.QRString == "" || qr.Amount == nil || !qr.Amount.Equal(payment.Amount) || qr.Currency != payment.Currency {
		log.Printf("PayWay QR response was invalid for %s", ref)
		paymentUncertain(c, ref)
		return
	}
	if err := h.db.WithContext(c.Request.Context()).Model(&models.Payment{}).Where("payment_id = ?", payment.PaymentID).
		Updates(map[string]any{"qr_string": qr.QRString, "qr_image": qr.QRImage, "qr_deeplink": qr.Deeplink}).Error; err != nil {
		log.Printf("PayWay QR persistence failed for %s: %v", ref, err)
		paymentUncertain(c, ref)
		return
	}
	if err := h.db.WithContext(c.Request.Context()).First(&payment, "payment_id = ?", payment.PaymentID).Error; err != nil {
		paymentFailure(c, err)
		return
	}
	pkg.OK(c, gin.H{"payment": paymentView(payment), "qr_string": qr.QRString, "qr_image": qr.QRImage, "abapay_deeplink": qr.Deeplink})
}

type generateQRRequest struct {
	BookingID int64 `json:"booking_id"`
}

func (h *PayWayHandler) qrRequest(payment models.Payment, lifetime int, now time.Time) gin.H {
	reqTime := now.UTC().Format("20060102150405")
	callback := base64.StdEncoding.EncodeToString([]byte(h.config.CallbackURL))
	amount := payment.Amount.StringFixed(2)
	life := strconv.Itoa(lifetime)
	hash := paywayHash(h.config.PublicKey, reqTime+h.config.MerchantID+payment.TransactionRef+amount+"purchase"+"abapay_khqr"+callback+"USD"+life+"template3_color")
	return gin.H{"req_time": reqTime, "merchant_id": h.config.MerchantID, "tran_id": payment.TransactionRef,
		"amount": json.Number(amount), "purchase_type": "purchase", "payment_option": "abapay_khqr",
		"callback_url": callback, "currency": "USD", "lifetime": lifetime, "qr_image_template": "template3_color", "hash": hash}
}

// An ambiguous provider result must not create another potentially payable QR.
func paymentUncertain(c *gin.Context, ref string) {
	c.JSON(http.StatusConflict, gin.H{"success": false, "data": gin.H{"transaction_ref": ref},
		"error": gin.H{"code": "PAYMENT_RECONCILIATION_REQUIRED", "message": "QR result unavailable; verify the transaction before retrying"}})
}

func (h *PayWayHandler) ownedPayment(c *gin.Context) (models.Payment, bool) {
	var payment models.Payment
	passengerID, ok := holdPassengerID(c)
	if !ok {
		return payment, false
	}
	ref := c.Param("tran_id")
	if len(ref) == 0 || len(ref) > 100 {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_REQUEST", "Invalid transaction reference")
		return payment, false
	}
	err := h.db.WithContext(c.Request.Context()).Table("payments").
		Select("payments.payment_id, payments.booking_id, payments.transaction_ref, payments.amount, payments.currency, payments.payment_status, payments.paid_at").
		Joins("JOIN booking ON booking.booking_id = payments.booking_id").
		Where("payments.transaction_ref = ? AND booking.passenger_id = ?", ref, passengerID).Take(&payment).Error
	if err != nil {
		paymentFailure(c, err)
		return payment, false
	}
	return payment, true
}

// GetPaymentStatus returns the caller's payment without contacting ABA.
// @Summary Get Payment Status
// @Security BearerAuth
// @Tags Payments
// @Produce json
// @Param tran_id path string true "Transaction ID"
// @Success 200 {object} pkg.Response{data=handlers.paymentResult}
// @Router /api/v1/payments/{tran_id} [get]
func (h *PayWayHandler) GetPaymentStatus(c *gin.Context) {
	if payment, ok := h.ownedPayment(c); ok {
		pkg.OK(c, paymentView(payment))
	}
}

// VerifyPayment checks ABA directly; callback and client use the same reconciliation.
// @Summary Verify Payment with ABA
// @Security BearerAuth
// @Tags Payments
// @Produce json
// @Param tran_id path string true "Transaction ID"
// @Success 200 {object} pkg.Response{data=handlers.paymentResult}
// @Router /api/v1/payments/{tran_id}/verify [post]
func (h *PayWayHandler) VerifyPayment(c *gin.Context) {
	payment, ok := h.ownedPayment(c)
	if !ok || !h.available(c) {
		return
	}
	if err := h.reconcile(c, &payment); err != nil {
		paymentFailure(c, err)
		return
	}
	pkg.OK(c, paymentView(payment))
}

func (h *PayWayHandler) reconcile(c *gin.Context, payment *models.Payment) error {
	var result paywayCheckResponse
	err := h.post(c, "check-transaction-2", h.checkRequest(payment.TransactionRef, time.Now()), &result)
	if err != nil {
		log.Printf("PayWay verification failed for %s: %v", payment.TransactionRef, err)
		return newAuthErr(http.StatusBadGateway, "PAYWAY_ERROR", "Could not verify payment with ABA")
	}
	if err := validatePaywayCheck(*payment, result); err != nil {
		log.Printf("PayWay verification rejected for %s: %v", payment.TransactionRef, err)
		return newAuthErr(http.StatusBadGateway, "PAYWAY_MISMATCH", "ABA transaction could not be reconciled")
	}
	if result.Data.Status == "PENDING" {
		return h.db.WithContext(c.Request.Context()).First(payment, "payment_id = ?", payment.PaymentID).Error
	}
	return h.confirmPayment(c, payment, result.Data.Approval)
}

func (h *PayWayHandler) checkRequest(ref string, now time.Time) gin.H {
	reqTime := now.UTC().Format("20060102150405")
	return gin.H{"req_time": reqTime, "merchant_id": h.config.MerchantID, "tran_id": ref,
		"hash": paywayHash(h.config.PublicKey, reqTime+h.config.MerchantID+ref)}
}

func validatePaywayCheck(payment models.Payment, result paywayCheckResponse) error {
	d := result.Data
	if result.Status.code() != "00" || result.Status.TranID != payment.TransactionRef || d == nil ||
		d.StatusCode == nil || d.OriginalAmount == nil || !d.OriginalAmount.Equal(payment.Amount) {
		return errors.New("invalid transaction or original amount")
	}
	if d.Status == "PENDING" && *d.StatusCode == 2 {
		return nil
	}
	if d.Status != "APPROVED" || *d.StatusCode != 0 || d.TotalAmount == nil ||
		d.PaymentAmount == nil || d.RefundAmount == nil || !d.TotalAmount.Equal(payment.Amount) ||
		!d.PaymentAmount.Equal(payment.Amount) || !d.RefundAmount.IsZero() || d.Currency != payment.Currency {
		return errors.New("transaction is not fully paid in the expected currency")
	}
	return nil
}

func (h *PayWayHandler) confirmPayment(c *gin.Context, payment *models.Payment, approval string) error {
	return h.db.WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		var reference models.Booking
		if err := tx.First(&reference, "booking_id = ?", payment.BookingID).Error; err != nil {
			return err
		}
		var trip models.Trip
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&trip, "trip_id = ?", reference.TripID).Error; err != nil {
			return err
		}
		var booking models.Booking
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&booking, "booking_id = ?", payment.BookingID).Error; err != nil {
			return err
		}
		var locked models.Payment
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&locked, "payment_id = ?", payment.PaymentID).Error; err != nil {
			return err
		}
		if locked.PaymentStatus == models.PaymentPaid && booking.BookingStatus == models.BookingStatusConfirmed {
			*payment = locked
			return nil
		}
		if locked.PaymentStatus != models.PaymentPending || booking.BookingStatus != models.BookingStatusPending {
			return newAuthErr(http.StatusConflict, "PAYMENT_RECONCILIATION_REQUIRED", "Payment or booking requires manual reconciliation")
		}
		if !locked.Amount.Equal(payment.Amount) || locked.Currency != payment.Currency ||
			(trip.Status != models.TripStatusScheduled && trip.Status != models.TripStatusBoarding) || !trip.DepartureDatetime.After(time.Now()) {
			return newAuthErr(http.StatusConflict, "PAYMENT_RECONCILIATION_REQUIRED", "Payment or trip requires manual reconciliation")
		}
		var count int64
		if err := tx.Model(&models.BookingSeat{}).Where("booking_id = ? AND is_active = ?", booking.BookingID, true).Count(&count).Error; err != nil {
			return err
		}
		if count == 0 {
			return newAuthErr(http.StatusConflict, "PAYMENT_RECONCILIATION_REQUIRED", "Booking has no active seats")
		}
		seats := tx.Model(&models.TripSeat{}).
			Where("trip_id = ? AND status = ? AND trip_seat_id IN (SELECT trip_seat_id FROM booking_seat WHERE booking_id = ? AND is_active = ?)",
				trip.TripID, models.TripSeatStatusHeld, booking.BookingID, true).
			Updates(map[string]any{"status": models.TripSeatStatusBooked, "held_by_passenger_id": nil, "hold_expires_at": nil})
		if seats.Error != nil {
			return seats.Error
		}
		if seats.RowsAffected != count {
			return newAuthErr(http.StatusConflict, "PAYMENT_RECONCILIATION_REQUIRED", "Booking seats require manual reconciliation")
		}
		now := time.Now()
		updates := map[string]any{"payment_status": models.PaymentPaid, "paid_at": now}
		if approval != "" {
			updates["aba_approval_code"] = approval
		}
		if err := tx.Model(&locked).Updates(updates).Error; err != nil {
			return err
		}
		if err := tx.Model(&booking).Update("booking_status", models.BookingStatusConfirmed).Error; err != nil {
			return err
		}
		return tx.First(payment, "payment_id = ?", locked.PaymentID).Error
	})
}

// callbackSignature implements PayWay's sorted-value HMAC-SHA512 callback format.
func callbackSignature(body []byte, key string) (string, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil || fields == nil {
		return "", errors.New("invalid callback JSON")
	}
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var value strings.Builder
	for _, field := range keys {
		raw := fields[field]
		var text string
		switch {
		case bytes.Equal(raw, []byte("null")), bytes.Equal(raw, []byte("false")):
		case bytes.Equal(raw, []byte("true")):
			value.WriteString("1")
		case len(raw) > 0 && raw[0] == '"':
			if err := json.Unmarshal(raw, &text); err != nil {
				return "", err
			}
			value.WriteString(text)
		default:
			n, err := strconv.ParseFloat(string(raw), 64)
			if err != nil {
				return "", errors.New("unsupported callback field")
			}
			value.WriteString(strconv.FormatFloat(n, 'f', -1, 64))
		}
	}
	return paywayHash(key, value.String()), nil
}

// PaymentCallback validates ABA's signature, then independently verifies the payment.
// @Summary ABA payment callback
// @Tags Payments
// @Accept json
// @Produce json
// @Success 200 {object} pkg.Response
// @Router /api/v1/payments/callback [post]
func (h *PayWayHandler) PaymentCallback(c *gin.Context) {
	if !h.available(c) {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10))
	if err != nil {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_CALLBACK", "Invalid callback body")
		return
	}
	signature, err := callbackSignature(body, h.config.PublicKey)
	if err != nil || !hmac.Equal([]byte(signature), []byte(c.GetHeader("X-PAYWAY-HMAC-SHA512"))) {
		pkg.Fail(c, http.StatusUnauthorized, "INVALID_SIGNATURE", "Invalid callback signature")
		return
	}
	var payload struct {
		TransactionRef string           `json:"tran_id"`
		Status         string           `json:"status"`
		Amount         *decimal.Decimal `json:"original_amount"`
		Currency       string           `json:"original_currency"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.TransactionRef == "" || len(payload.TransactionRef) > 20 || payload.Status != "0" || payload.Amount == nil {
		pkg.Fail(c, http.StatusBadRequest, "INVALID_CALLBACK", "Invalid callback fields")
		return
	}
	var payment models.Payment
	if err := h.db.WithContext(c.Request.Context()).Where("transaction_ref = ?", payload.TransactionRef).First(&payment).Error; err != nil {
		paymentFailure(c, err)
		return
	}
	if !payload.Amount.Equal(payment.Amount) || payload.Currency != payment.Currency {
		pkg.Fail(c, http.StatusConflict, "PAYMENT_MISMATCH", "Callback amount or currency does not match")
		return
	}
	if err := h.reconcile(c, &payment); err != nil {
		paymentFailure(c, err)
		return
	}
	if payment.PaymentStatus != models.PaymentPaid {
		pkg.Fail(c, http.StatusServiceUnavailable, "PAYMENT_PENDING", "ABA has not confirmed payment yet")
		return
	}
	pkg.OK(c, gin.H{"transaction_ref": payment.TransactionRef})
}
