package handlers

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"transport_api/config"
	"transport_api/models"

	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

func TestCallbackSignature(t *testing.T) {
	body := []byte(`{"tran_id":"abc","status":"0","original_currency":"USD","original_amount":0.01}`)
	got, err := callbackSignature(body, "test-secret")
	if err != nil {
		t.Fatal(err)
	}
	const want = "FzSE/UwmZlsIVXc3TplR1ygOnza6jSoQ8ALraI/X0IiHA6PMgPBnvRBm8rqftIPD+dBJnkwhiyoX/XvPVJVR9A=="
	if got != want {
		t.Fatalf("signature = %q, want %q", got, want)
	}
	if _, err := callbackSignature([]byte(`{"nested":{"a":1}}`), "test-secret"); err == nil {
		t.Fatal("unsupported callback values must be rejected")
	}
}

func TestCallbackRejectsForgedSignature(t *testing.T) {
	gin.SetMode(gin.TestMode)
	body := `{"tran_id":"abc","status":"0","original_currency":"USD","original_amount":0.01}`
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/payments/callback", strings.NewReader(body))
	c.Request.Header.Set("X-PAYWAY-HMAC-SHA512", "forged")
	h := &PayWayHandler{ready: true, config: config.PayWayConfig{PublicKey: "test-secret"}}
	h.PaymentCallback(c)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Code)
	}
}

func TestPayWayCheckRequest(t *testing.T) {
	var request map[string]string
	client := &http.Client{Transport: testRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path != "/api/payment-gateway/v1/payments/check-transaction-2" || r.Method != http.MethodPost {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Error(err)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"PENDING","payment_status_code":2,"original_amount":25}}`)), Header: make(http.Header)}, nil
	})}
	h := &PayWayHandler{config: config.PayWayConfig{MerchantID: "merchant", PublicKey: "key", APIURL: "https://example.test/api/payment-gateway/v1/payments/purchase"}, client: client}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", bytes.NewReader(nil))
	reqTime := "20261202010500"
	var response paywayCheckResponse
	when := time.Date(2026, 12, 2, 1, 5, 0, 0, time.UTC)
	err := h.post(c, "check-transaction-2", h.checkRequest("abc", when), &response)
	if err != nil {
		t.Fatal(err)
	}
	mac := hmac.New(sha512.New, []byte("key"))
	_, _ = mac.Write([]byte(reqTime + "merchant" + "abc"))
	if request["hash"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("incorrect check-transaction signature")
	}
	if err := validatePaywayCheck(models.Payment{TransactionRef: "abc", Amount: decimal.RequireFromString("25"), Currency: "USD"}, response); err != nil {
		t.Fatal(err)
	}
}

type testRoundTripper func(*http.Request) (*http.Response, error)

func (f testRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestPayWayQRRequestHash(t *testing.T) {
	h := &PayWayHandler{config: config.PayWayConfig{MerchantID: "merchant", PublicKey: "key", CallbackURL: "https://example.test/callback"}}
	payment := models.Payment{TransactionRef: "abc", Amount: decimal.RequireFromString("25.00")}
	request := h.qrRequest(payment, 6, time.Date(2026, 12, 2, 1, 5, 0, 0, time.UTC))
	callback := base64.StdEncoding.EncodeToString([]byte("https://example.test/callback"))
	mac := hmac.New(sha512.New, []byte("key"))
	_, _ = mac.Write([]byte("20261202010500" + "merchant" + "abc" + "25.00" + "purchase" + "abapay_khqr" + callback + "USD" + "6" + "template3_color"))
	if request["hash"] != base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
		t.Fatal("incorrect QR request signature")
	}
	if request["amount"] != json.Number("25.00") || request["callback_url"] != callback {
		t.Fatal("incorrect QR request fields")
	}
}

func TestValidatePaywayCheck(t *testing.T) {
	payment := models.Payment{TransactionRef: "abc", Amount: decimal.RequireFromString("25.00"), Currency: "USD"}
	cases := []struct {
		name string
		body string
		ok   bool
	}{
		{"approved", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"APPROVED","payment_status_code":0,"original_amount":25,"total_amount":25,"payment_amount":25,"refund_amount":0,"payment_currency":"USD"}}`, true},
		{"pending", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"PENDING","payment_status_code":2,"original_amount":25,"payment_currency":""}}`, true},
		{"wrong transaction", `{"status":{"code":"00","tran_id":"other"},"data":{"payment_status":"PENDING","payment_status_code":2,"original_amount":25}}`, false},
		{"wrong amount", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"PENDING","payment_status_code":2,"original_amount":24}}`, false},
		{"wrong currency", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"APPROVED","payment_status_code":0,"original_amount":25,"total_amount":25,"payment_amount":25,"refund_amount":0,"payment_currency":"KHR"}}`, false},
		{"preauthorization", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"PRE-AUTH","payment_status_code":0,"original_amount":25,"total_amount":25,"payment_amount":25,"refund_amount":0,"payment_currency":"USD"}}`, false},
		{"missing status code", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"APPROVED","original_amount":25,"total_amount":25,"payment_amount":25,"refund_amount":0,"payment_currency":"USD"}}`, false},
		{"refunded", `{"status":{"code":"00","tran_id":"abc"},"data":{"payment_status":"APPROVED","payment_status_code":0,"original_amount":25,"total_amount":25,"payment_amount":25,"refund_amount":1,"payment_currency":"USD"}}`, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var response paywayCheckResponse
			if err := json.Unmarshal([]byte(tc.body), &response); err != nil {
				t.Fatal(err)
			}
			if err := validatePaywayCheck(payment, response); (err == nil) != tc.ok {
				t.Fatalf("validation error = %v, want success %t", err, tc.ok)
			}
		})
	}
}
