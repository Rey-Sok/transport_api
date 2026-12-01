package handlers

import (
	"net/http"

	"github.com/gin-gonic/gin"
)

type SwaggerHealthResponse struct {
	Message string `json:"message"`
	Status  string `json:"status"`
}

// @Summary Health
// @Description Access: Public.
// @Tags Health
// @Produce json
// @Success 200 {object} handlers.SwaggerHealthResponse "Success"
// @Router / [get]
func Health(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{
		"message": "Transport API is running!",
		"status":  "OK",
	})
}
