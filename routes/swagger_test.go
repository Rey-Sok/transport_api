package routes

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"transport_api/config"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

func TestRegisterSwaggerServesUIAndSpec(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerSwagger(router)

	for _, path := range []string{
		"/swagger/index.html",
		"/swagger/swagger-initializer.js",
		"/swagger/doc.json",
	} {
		response := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodGet, path, nil)
		router.ServeHTTP(response, request)

		if response.Code != http.StatusOK {
			t.Errorf("GET %s returned status %d, want %d", path, response.Code, http.StatusOK)
		}

		if response.Body.Len() == 0 {
			t.Errorf("GET %s returned an empty response", path)
		}
		if path == "/swagger/doc.json" && !strings.Contains(response.Body.String(), `"swagger": "2.0"`) {
			t.Errorf("GET %s did not return the generated OpenAPI document", path)
		}
		if path == "/swagger/swagger-initializer.js" && !strings.Contains(response.Body.String(), `docExpansion: "list"`) {
			t.Errorf("GET %s does not list endpoints with details collapsed by default", path)
		}
		if path == "/swagger/swagger-initializer.js" && !strings.Contains(response.Body.String(), `requestInterceptor`) {
			t.Errorf("GET %s does not configure JWT authorization", path)
		}
	}
}

func TestPaymentQRRouteAndSwagger(t *testing.T) {
	gin.SetMode(gin.TestMode)
	t.Setenv("RESEND_API_KEY", "test")
	t.Setenv("RESEND_FROM_EMAIL", "test@example.com")
	t.Setenv("JWT_SECRET", "test-secret")
	t.Setenv("JWT_ACCESS_EXPIRATION_MINUTES", "15")
	t.Setenv("JWT_REFRESH_EXPIRATION_DAYS", "30")
	t.Setenv("ABA_MERCHANT_ID", "")
	previousDB := config.DB
	config.DB = &gorm.DB{}
	t.Cleanup(func() { config.DB = previousDB })

	router := gin.New()
	SetupRoutes(router)
	for _, tc := range []struct {
		path string
		want int
	}{
		{"/api/v1/payments/qr", http.StatusNotFound},
		{"/api/v1/payments/gen_qr", http.StatusUnauthorized},
	} {
		w := httptest.NewRecorder()
		router.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, nil))
		if w.Code != tc.want {
			t.Errorf("POST %s: got %d, want %d", tc.path, w.Code, tc.want)
		}
	}

	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/swagger/doc.json", nil))
	var spec struct {
		Paths map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	if _, ok := spec.Paths["/api/v1/payments/qr"]; ok {
		t.Error("removed payment QR route is still documented")
	}
	if _, ok := spec.Paths["/api/v1/payments/gen_qr"]; !ok {
		t.Error("payment gen_qr route is missing from Swagger")
	}
	if _, ok := spec.Paths["/api/v1/routes/{id}/stops"]; ok {
		t.Error("removed route stops endpoint is still documented")
	}
	if _, ok := spec.Paths["/api/v1/routes/{id}/stations"]; !ok {
		t.Error("route stations endpoint is missing from Swagger")
	}
	w = httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/api/v1/routes/1/stops", nil))
	if w.Code != http.StatusNotFound {
		t.Errorf("removed route stops endpoint returned %d", w.Code)
	}
}
