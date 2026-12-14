package controller

import (
	"errors"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// cnyPlanRequest 用字符串传递人民币金额，避免浮点误差进入套餐定价。
type cnyPlanRequest struct {
	Title             string `json:"title"`
	Price             string `json:"price"`
	Budget            string `json:"budget"`
	DurationUnit      string `json:"duration_unit"`
	DurationValue     int    `json:"duration_value"`
	CustomSeconds     int64  `json:"custom_seconds"`
	ResetPeriod       string `json:"reset_period"`
	ResetSeconds      int64  `json:"reset_seconds"`
	Enabled           bool   `json:"enabled"`
	MaxPurchases      int    `json:"max_purchases"`
	AllowWalletExcess bool   `json:"allow_wallet_excess"`
}

// parseCNYPlanAmount 将元为单位的金额转换为人民币记账单位，拒绝超过八位小数的输入。
func parseCNYPlanAmount(value string) (billingexpr.CNYAmount, error) {
	text := strings.TrimSpace(value)
	if text == "" || len(text) > 24 || strings.ContainsAny(text, "eE") {
		return 0, common.NewMessage("Invalid CNY amount")
	}
	amount, err := decimal.NewFromString(text)
	if err != nil || amount.IsNegative() || !amount.Equal(amount.Truncate(8)) {
		return 0, common.NewMessage("Invalid CNY amount")
	}
	if amount.GreaterThan(decimal.NewFromInt(1_000_000_000)) {
		return 0, common.NewMessage("CNY amount is too large")
	}
	units, err := billingexpr.SettleCNY(amount, decimal.NewFromInt(1), true)
	if err != nil {
		return 0, common.NewMessage("Invalid CNY amount")
	}
	return units, nil
}

// buildCNYPlan 校验请求并生成待保存的套餐。
func buildCNYPlan(req cnyPlanRequest) (model.CNYSubscriptionPlan, error) {
	plan := model.CNYSubscriptionPlan{}
	plan.Title = strings.TrimSpace(req.Title)
	if plan.Title == "" || len(plan.Title) > 128 {
		return plan, common.NewMessage("Subscription plan title cannot be empty")
	}
	price, err := parseCNYPlanAmount(req.Price)
	if err != nil {
		return plan, err
	}
	budget, err := parseCNYPlanAmount(req.Budget)
	if err != nil {
		return plan, err
	}
	switch req.DurationUnit {
	case model.SubscriptionDurationYear, model.SubscriptionDurationMonth,
		model.SubscriptionDurationDay, model.SubscriptionDurationHour:
		if req.DurationValue <= 0 || req.DurationValue > 100_000 {
			return plan, common.NewMessage("Subscription duration must be greater than zero")
		}
	case model.SubscriptionDurationCustom:
		if req.CustomSeconds <= 0 || req.CustomSeconds > 3_153_600_000 {
			return plan, common.NewMessage("Custom subscription duration must be greater than zero seconds")
		}
	default:
		return plan, common.NewMessage("Invalid subscription duration unit")
	}
	resetPeriod := model.NormalizeResetPeriod(req.ResetPeriod)
	if resetPeriod == model.SubscriptionResetCustom {
		if req.ResetSeconds <= 0 || req.ResetSeconds > 3_153_600_000 {
			return plan, common.NewMessage("Custom reset cycle must be greater than zero seconds")
		}
	} else {
		req.ResetSeconds = 0
	}
	if req.MaxPurchases < 0 {
		return plan, common.NewMessage("Purchase limit cannot be negative")
	}
	plan.Price = price
	plan.Budget = budget
	plan.DurationUnit = req.DurationUnit
	plan.DurationValue = req.DurationValue
	plan.CustomSeconds = req.CustomSeconds
	plan.ResetPeriod = resetPeriod
	plan.ResetSeconds = req.ResetSeconds
	plan.Enabled = req.Enabled
	plan.MaxPurchases = req.MaxPurchases
	plan.AllowWalletExcess = req.AllowWalletExcess
	return plan, nil
}

// cnyPlanResponse 以字符串返回人民币金额，前端不需要做浮点换算。
func cnyPlanResponse(plan model.CNYSubscriptionPlan) gin.H {
	return gin.H{
		"id": plan.ID, "title": plan.Title, "currency": "CNY",
		"price": plan.Price.String(), "budget": plan.Budget.String(),
		"duration_unit": plan.DurationUnit, "duration_value": plan.DurationValue,
		"custom_seconds": plan.CustomSeconds,
		"reset_period":   plan.ResetPeriod, "reset_seconds": plan.ResetSeconds,
		"enabled": plan.Enabled, "max_purchases": plan.MaxPurchases,
		"allow_wallet_excess": plan.AllowWalletExcess,
	}
}

// AdminListCNYSubscriptionPlans 返回全部人民币套餐，包含已停用的套餐。
func AdminListCNYSubscriptionPlans(c *gin.Context) {
	var plans []model.CNYSubscriptionPlan
	if err := model.DB.WithContext(c.Request.Context()).Order("id").Find(&plans).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	result := make([]gin.H, 0, len(plans))
	for _, plan := range plans {
		result = append(result, cnyPlanResponse(plan))
	}
	common.ApiSuccess(c, result)
}

// AdminCreateCNYSubscriptionPlan 新增人民币套餐。
func AdminCreateCNYSubscriptionPlan(c *gin.Context) {
	var req cnyPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	plan, err := buildCNYPlan(req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	if err := model.DB.WithContext(c.Request.Context()).Create(&plan).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	common.ApiSuccess(c, cnyPlanResponse(plan))
}

// AdminUpdateCNYSubscriptionPlan 覆盖已有人民币套餐，已售出的套餐保留购买时的快照。
func AdminUpdateCNYSubscriptionPlan(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	if id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	var req cnyPlanRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		common.ApiErrorT(c, "Invalid parameters")
		return
	}
	plan, err := buildCNYPlan(req)
	if err != nil {
		common.ApiError(c, err)
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	var existing model.CNYSubscriptionPlan
	if err := db.Take(&existing, id).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			common.ApiErrorT(c, "Subscription plan not found")
			return
		}
		common.ApiError(c, err)
		return
	}
	if err := db.Model(&existing).Updates(map[string]any{
		"title": plan.Title, "price": plan.Price, "budget": plan.Budget,
		"duration_unit": plan.DurationUnit, "duration_value": plan.DurationValue,
		"custom_seconds": plan.CustomSeconds,
		"reset_period":   plan.ResetPeriod, "reset_seconds": plan.ResetSeconds,
		"enabled": plan.Enabled, "max_purchases": plan.MaxPurchases,
		"allow_wallet_excess": plan.AllowWalletExcess,
	}).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	plan.ID = id
	common.ApiSuccess(c, cnyPlanResponse(plan))
}

// AdminDeleteCNYSubscriptionPlan 删除套餐，已购买的套餐保留各自的冻结快照。
func AdminDeleteCNYSubscriptionPlan(c *gin.Context) {
	id, _ := strconv.Atoi(c.Param("id"))
	if id <= 0 {
		common.ApiErrorT(c, "Invalid ID")
		return
	}
	result := model.DB.WithContext(c.Request.Context()).Delete(&model.CNYSubscriptionPlan{}, id)
	if result.Error != nil {
		common.ApiError(c, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		common.ApiErrorT(c, "Subscription plan not found")
		return
	}
	common.ApiSuccess(c, nil)
}
