package relay

import (
	"errors"
	"fmt"
	"math"
	"net/http"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relay/helper"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

const cnyChatPricesOption = "billing_setting.cny_chat_prices"
const cnyImagePricesOption = "billing_setting.cny_image_prices"

// prepareCNYRequestBilling 为显式配置了人民币价格的文本或图片请求预扣。
func prepareCNYRequestBilling(c *gin.Context, info *relaycommon.RelayInfo, tokens int) (bool, *types.NewAPIError) {
	image := info.RelayMode == relayconstant.RelayModeImagesGenerations || info.RelayMode == relayconstant.RelayModeImagesEdits
	option := cnyChatPricesOption
	if image {
		option = cnyImagePricesOption
	}
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[option]
	common.OptionMapRWMutex.RUnlock()
	if raw == "" {
		return false, nil
	}
	var prices map[string]string
	if err := common.UnmarshalJsonStr(raw, &prices); err != nil {
		return true, types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	price, configured := prices[info.OriginModelName]
	if !configured {
		return false, nil
	}

	if info.TokenGroup == "auto" {
		return true, types.NewErrorWithStatusCode(fmt.Errorf("CNY billing requires a fixed group"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	if image {
		if _, ok := info.Request.(*dto.ImageRequest); !ok {
			return true, types.NewErrorWithStatusCode(fmt.Errorf("CNY image billing requires an image request"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
	} else {
		request, ok := info.Request.(*dto.GeneralOpenAIRequest)
		if !ok || info.RelayMode != relayconstant.RelayModeChatCompletions ||
			len(request.Tools) != 0 || len(request.Functions) != 0 || len(request.Audio) != 0 ||
			len(request.Modalities) != 0 || request.WebSearchOptions != nil {
			return true, types.NewErrorWithStatusCode(fmt.Errorf("CNY chat billing requires a text chat request"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
		}
		for _, message := range request.Messages {
			if !message.IsStringContent() || len(message.Tools) != 0 {
				return true, types.NewErrorWithStatusCode(fmt.Errorf("CNY chat billing requires plain text messages"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
			}
		}
	}
	pricingInput, err := helper.ResolveIncomingBillingExprRequestInput(c, info, !image && billingexpr.UsedVars(price)["param"])
	if err == nil && image {
		pricingInput, err = helper.ResolveImageBillingRequestInput(c, info, pricingInput)
	}
	if err != nil {
		return true, types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	ratio := helper.HandleGroupRatio(c, info).GroupRatio
	if math.IsNaN(ratio) || math.IsInf(ratio, 0) || ratio < 0 {
		return true, types.NewErrorWithStatusCode(fmt.Errorf("invalid CNY group ratio"), types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	token := model.CNYTokenFunding{ID: info.TokenId, Required: !info.TokenUnlimited}
	if info.TokenUnlimited && common.CNYBillingOnly() {
		token.ID = 0
	}
	session, err := service.BeginCNYRequestBilling(c.Request.Context(), info.UserId, token, info.RequestId, price, decimal.NewFromFloat(ratio), tokens, pricingInput, info.UserSetting.BillingPreference)
	if errors.Is(err, model.ErrInsufficientCNYTokenBudget) {
		return true, types.NewErrorWithStatusCode(err, types.ErrorCodePreConsumeTokenQuotaFailed, http.StatusForbidden, types.ErrOptionWithSkipRetry())
	}
	if errors.Is(err, model.ErrInsufficientCNYBalance) {
		return true, types.NewErrorWithStatusCode(err, types.ErrorCodeInsufficientUserQuota, http.StatusForbidden, types.ErrOptionWithSkipRetry())
	}
	if err != nil {
		return true, types.NewErrorWithStatusCode(err, types.ErrorCodeModelPriceError, http.StatusBadRequest, types.ErrOptionWithSkipRetry())
	}
	info.CNYBilling = session
	info.CNYBillingGroup = info.UsingGroup
	return true, nil
}
