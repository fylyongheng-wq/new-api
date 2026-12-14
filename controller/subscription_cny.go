package controller

import (
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
)

// GetCNYSubscriptionPlans 返回以人民币计价的可购买套餐。
func GetCNYSubscriptionPlans(c *gin.Context) {
	if !cnyWalletEnabled() {
		c.Status(http.StatusNotFound)
		return
	}
	var plans []model.CNYSubscriptionPlan
	if err := model.DB.WithContext(c.Request.Context()).Where("enabled = ?", true).Order("id").Find(&plans).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	response := make([]gin.H, 0, len(plans))
	for _, plan := range plans {
		response = append(response, gin.H{
			"id": plan.ID, "title": plan.Title, "currency": "CNY", "price": plan.Price.String(),
			"budget": plan.Budget.String(), "duration_unit": plan.DurationUnit, "duration_value": plan.DurationValue,
			"custom_seconds": plan.CustomSeconds, "reset_period": plan.ResetPeriod, "reset_seconds": plan.ResetSeconds,
		})
	}
	common.ApiSuccess(c, response)
}

// PurchaseCNYSubscriptionFromWallet 以当前用户的钱包余额支付人民币套餐。
func PurchaseCNYSubscriptionFromWallet(c *gin.Context) {
	if !cnyWalletEnabled() {
		c.Status(http.StatusNotFound)
		return
	}
	var input struct {
		PlanID  int    `json:"plan_id"`
		OrderID string `json:"order_id"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		common.ApiError(c, common.NewMessage("Invalid parameters"))
		return
	}
	if err := model.PurchaseCNYSubscription(model.DB.WithContext(c.Request.Context()), c.GetInt("id"), input.PlanID, input.OrderID); err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, nil)
}
