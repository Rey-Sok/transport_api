package handlers

import (
	"transport_api/config"
	"transport_api/models"
	"transport_api/pkg"

	"github.com/gin-gonic/gin"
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
