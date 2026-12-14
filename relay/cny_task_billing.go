package relay

import (
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	"github.com/QuantumNous/new-api/relay/channel"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/service"
	"github.com/QuantumNous/new-api/setting/billing_setting"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// reserveCNYTask 按任务的锁定用量和人民币价格预扣，重试只补足差额。
func reserveCNYTask(c *gin.Context, info *relaycommon.RelayInfo, adaptor channel.TaskAdaptor, plugin jsplugin.PinnedPlugin) (*model.CNYTaskPrice, *dto.TaskError) {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap["billing_setting.cny_task_prices"]
	common.OptionMapRWMutex.RUnlock()
	var prices map[string]string
	if raw != "" {
		if err := common.UnmarshalJsonStr(raw, &prices); err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "model_price_error", http.StatusBadRequest)
		}
	}
	expression, configured := prices[info.OriginModelName]
	if !configured {
		if common.CNYBillingOnly() || info.CNYTaskReserved {
			return nil, service.TaskErrorWrapperLocal(fmt.Errorf("CNY task price required"), "model_price_error", http.StatusBadRequest)
		}
		return nil, nil
	}
	if info.Billing != nil {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("task billing currency changed during retry"), "model_price_error", http.StatusBadRequest)
	}
	var schema map[string]jsplugin.UsageFieldSchema
	if plugin.Plugin != nil {
		schema, _ = plugin.Plugin.Meta.UsageForModels(info.UpstreamModelName, info.OriginModelName)
	}
	if !billing_setting.TaskExprCompatible(expression, schema) {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("CNY task price references unavailable usage"), "model_price_error", http.StatusBadRequest)
	}
	var facts map[string]any
	if provider, ok := adaptor.(channel.TaskValidatedUsageFactsProvider); ok {
		var err error
		facts, err = provider.ExtractUsageFactsValidated(c, info)
		if err != nil {
			return nil, service.TaskErrorWrapperLocal(err, "plugin_usage_invalid", http.StatusBadRequest)
		}
	} else if len(billingexpr.UsedUsageKeys(expression)) > 0 {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("CNY task price requires validated usage"), "model_price_error", http.StatusBadRequest)
	}
	ratio := helper.HandleGroupRatio(c, info).GroupRatio
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
		return nil, service.TaskErrorWrapperLocal(fmt.Errorf("invalid CNY group ratio"), "model_price_error", http.StatusBadRequest)
	}
	price := &model.CNYTaskPrice{RequestID: info.RequestId, Expression: expression, GroupRatio: decimal.NewFromFloat(ratio), Usage: facts, Source: info.BillingSource}
	estimate, err := price.Amount(nil)
	if err != nil {
		return nil, service.TaskErrorWrapperLocal(err, "model_price_error", http.StatusBadRequest)
	}
	price.Estimate = estimate
	db := model.DB.WithContext(c.Request.Context())
	if info.CNYTaskReserved {
		err = model.ExtendCNYReservation(db, info.UserId, price.RequestID, estimate)
	} else {
		token := model.CNYTokenFunding{ID: info.TokenId, Required: !info.TokenUnlimited}
		if info.TokenUnlimited && common.CNYBillingOnly() {
			token.ID = 0
		}
		price.Source, err = model.ReserveCNYBalance(db, info.UserId, token, price.RequestID, estimate, info.UserSetting.BillingPreference)
	}
	if err != nil {
		if errors.Is(err, model.ErrInsufficientCNYTokenBudget) || errors.Is(err, model.ErrInsufficientCNYBalance) {
			return nil, service.TaskErrorWrapperLocal(err, "insufficient_user_quota", http.StatusForbidden)
		}
		return nil, service.TaskErrorWrapperLocal(err, "task_billing_reservation_failed", http.StatusInternalServerError)
	}
	info.CNYTaskReserved = true
	info.BillingSource = price.Source
	return price, nil
}
