package controller

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/Calcium-Ion/go-epay/epay"
	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/operation_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

const cnyEpayTradePrefix = "CNYE"

// cnyWalletEnabled 判断是否开放独立的人民币钱包接口。
func cnyWalletEnabled() bool {
	common.OptionMapRWMutex.RLock()
	defer common.OptionMapRWMutex.RUnlock()
	return common.OptionMap["billing_setting.cny_wallet_enabled"] == "true"
}

// GetCNYWallet 返回当前用户的人民币余额和按时间倒序排列的充值单。
func GetCNYWallet(c *gin.Context) {
	if !cnyWalletEnabled() {
		c.Status(http.StatusNotFound)
		return
	}
	db := model.DB.WithContext(c.Request.Context())
	userID := c.GetInt("id")
	var wallet model.CNYWallet
	if err := db.Where("user_id = ?", userID).Take(&wallet).Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
		common.ApiError(c, err)
		return
	}

	page := common.GetPageQuery(c)
	query := db.Model(&model.CNYTopUp{}).Where("user_id = ?", userID)
	var total int64
	if err := query.Count(&total).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	var orders []model.CNYTopUp
	if err := query.Order("id DESC").Offset(page.GetStartIdx()).Limit(page.GetPageSize()).Find(&orders).Error; err != nil {
		common.ApiError(c, err)
		return
	}
	items := make([]gin.H, 0, len(orders))
	for _, order := range orders {
		items = append(items, gin.H{
			"trade_no": order.TradeNo, "amount": order.Amount.String(), "status": order.Status,
			"payment_method": order.PaymentMethod, "created_at": order.CreatedAt, "completed_at": order.CompletedAt,
		})
	}
	page.SetTotal(int(total))
	page.SetItems(items)

	enabled := isEpayTopUpEnabled()
	payMethods := []map[string]string{}
	if enabled {
		payMethods = operation_setting.PayMethods
	}
	common.ApiSuccess(c, gin.H{
		"currency": "CNY", "balance": wallet.Balance.String(), "topups": page,
		"enable_online_topup": enabled, "pay_methods": payMethods,
		"min_topup": decimal.NewFromInt(int64(operation_setting.MinTopUp)).StringFixed(8),
	})
}

// parseCNYEpayAmount 将网关以元表示的金额转换为人民币记账单位，拒绝小于分的尾数。
func parseCNYEpayAmount(value string) (billingexpr.CNYAmount, error) {
	if len(value) == 0 || len(value) > 24 || strings.ContainsAny(value, "eE") {
		return 0, model.ErrInvalidTopUpQuota
	}
	d, err := decimal.NewFromString(value)
	if err != nil || !d.IsPositive() || !d.Equal(d.Truncate(2)) {
		return 0, model.ErrInvalidTopUpQuota
	}
	return billingexpr.SettleCNY(d, decimal.NewFromInt(1), true)
}

// RequestCNYEpay 按人民币原额创建易支付充值单。
func RequestCNYEpay(c *gin.Context) {
	if !cnyWalletEnabled() {
		c.Status(http.StatusNotFound)
		return
	}
	if !isEpayTopUpEnabled() {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	var req struct {
		Amount        string `json:"amount"`
		PaymentMethod string `json:"payment_method"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		paymentError(c, common.NewMessage("Invalid parameters"))
		return
	}
	amount, err := parseCNYEpayAmount(req.Amount)
	if err != nil {
		paymentError(c, err)
		return
	}
	yuan := decimal.New(int64(amount), -8)
	minimum := operation_setting.MinTopUp
	if yuan.LessThan(decimal.NewFromInt(int64(minimum))) {
		paymentError(c, common.NewMessage("Top-up amount cannot be less than {{min}}", map[string]any{"min": minimum}))
		return
	}
	if !operation_setting.ContainsPayMethod(req.PaymentMethod) {
		paymentError(c, common.NewMessage("Payment method does not exist"))
		return
	}
	client := GetEpayClient()
	if client == nil {
		paymentError(c, common.NewMessage("Payment information has not been configured by administrator"))
		return
	}
	notifyURL, err := url.Parse(service.GetCallbackAddress() + "/api/user/epay/notify")
	if err != nil {
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	returnURL, err := url.Parse(paymentReturnPath("/wallet"))
	if err != nil {
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	userID := c.GetInt("id")
	tradeNo := fmt.Sprintf("%s%d%s%d", cnyEpayTradePrefix, userID, common.GetRandomString(12), time.Now().Unix())
	uri, params, err := client.Purchase(&epay.PurchaseArgs{
		Type: req.PaymentMethod, ServiceTradeNo: tradeNo, Name: tradeNo,
		Money: yuan.StringFixed(2), Device: epay.PC, NotifyUrl: notifyURL, ReturnUrl: returnURL,
	})
	if err != nil {
		paymentError(c, common.NewMessage("Failed to start payment"))
		return
	}
	if err := model.CreateCNYTopUp(model.DB.WithContext(c.Request.Context()), userID, tradeNo, req.PaymentMethod, amount); err != nil {
		paymentError(c, common.NewMessage("Failed to create order"))
		return
	}
	c.JSON(http.StatusOK, gin.H{"message": "success", "data": params, "url": uri})
}
