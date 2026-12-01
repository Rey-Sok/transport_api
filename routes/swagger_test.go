package routes

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestRegisterSwaggerServesUIAndSpec(t *testing.T) {
	gin.SetMode(gin.TestMode)
	router := gin.New()
	registerSwagger(router)

	for _, path := range []string{"/swagger/index.html", "/swagger/doc.json"} {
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
	}
}
