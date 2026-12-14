package service

import (
	"context"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/logger"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/gin-gonic/gin"
	"github.com/shopspring/decimal"
)

// CNYBillingSession 保存从预扣到最终结算期间固定使用的人民币价格。
type CNYBillingSession struct {
	pricing    *billingexpr.CNYExpression
	groupRatio decimal.Decimal
	userID     int
	requestID  string
	source     string
}

// BeginCNYBilling 以估算用量计算人民币费用，并在独立人民币钱包预扣。
func BeginCNYBilling(ctx context.Context, userID int, requestID, expression string, taskUsage bool, groupRatio decimal.Decimal, estimate billingexpr.TokenParams, request billingexpr.RequestInput) (*CNYBillingSession, error) {
	return beginCNYBilling(ctx, userID, model.CNYTokenFunding{}, requestID, expression, taskUsage, groupRatio, estimate, request, "wallet_only")
}

// beginCNYBilling 冻结计算方式和预扣时选定的人民币账户。
func beginCNYBilling(ctx context.Context, userID int, token model.CNYTokenFunding, requestID, expression string, taskUsage bool, groupRatio decimal.Decimal, estimate billingexpr.TokenParams, request billingexpr.RequestInput, preference string) (*CNYBillingSession, error) {
	pricing, err := billingexpr.CompileCNYExpression(expression, taskUsage)
	if err != nil {
		return nil, err
	}
	amount, _, err := pricing.Settle(estimate, request, groupRatio)
	if err != nil {
		return nil, err
	}
	source, err := model.ReserveCNYBalance(model.DB.WithContext(ctx), userID, token, requestID, amount, preference)
	if err != nil {
		return nil, err
	}
	return &CNYBillingSession{pricing: pricing, groupRatio: groupRatio, userID: userID, requestID: requestID, source: source}, nil
}

// FundingSource 返回预扣时选用的账户类型。
func (session *CNYBillingSession) FundingSource() string {
	return session.source
}

// Settle 以实际用量计算人民币费用，结算时自动补扣或退回预扣差额。
func (session *CNYBillingSession) Settle(ctx context.Context, actual billingexpr.TokenParams, request billingexpr.RequestInput) (billingexpr.CNYAmount, billingexpr.TraceResult, error) {
	amount, trace, err := session.pricing.Settle(actual, request, session.groupRatio)
	if err != nil {
		return 0, trace, err
	}
	if err := model.SettleCNYWallet(model.DB.WithContext(ctx), session.userID, session.requestID, amount); err != nil {
		return 0, trace, err
	}
	return amount, trace, nil
}

// Refund 退回请求预扣，通过同一个请求编号防止退款重试重复到账。
func (session *CNYBillingSession) Refund(ctx context.Context) error {
	return model.SettleCNYWallet(model.DB.WithContext(ctx), session.userID, session.requestID, 0)
}

// CNYRequestBilling 保留预扣时的请求条件和缺少上游用量时的估算值。
type CNYRequestBilling struct {
	*CNYBillingSession
	request  billingexpr.RequestInput
	estimate billingexpr.TokenParams
}

// BeginCNYRequestBilling 将请求用量估算交给人民币钱包，并冻结请求条件。
func BeginCNYRequestBilling(ctx context.Context, userID int, token model.CNYTokenFunding, requestID, expression string, groupRatio decimal.Decimal, promptTokens int, request billingexpr.RequestInput, preference string) (*CNYRequestBilling, error) {
	estimate := billingexpr.TokenParams{P: float64(promptTokens), Len: float64(promptTokens)}
	session, err := beginCNYBilling(ctx, userID, token, requestID, expression, false, groupRatio, estimate, request, preference)
	if err != nil {
		return nil, err
	}
	return &CNYRequestBilling{CNYBillingSession: session, request: request, estimate: estimate}, nil
}

// ReserveImage 按最终发往上游的图片数量补足预扣。
func (session *CNYRequestBilling) ReserveImage(ctx context.Context, count int) error {
	request := session.request
	request.ImageCount = &count
	amount, _, err := session.pricing.Settle(session.estimate, request, session.groupRatio)
	if err != nil {
		return err
	}
	if err := model.ExtendCNYReservation(model.DB.WithContext(ctx), session.userID, session.requestID, amount); err != nil {
		return err
	}
	session.request.ImageCount = &count
	return nil
}

// SettleUsage 按实际用量结算，缺少出图数量时沿用本次发送的请求数量。
func (session *CNYRequestBilling) SettleUsage(ctx context.Context, usage *dto.Usage, claude bool, imageCount *int) (billingexpr.CNYAmount, billingexpr.TraceResult, error) {
	params := session.estimate
	if usage != nil {
		params = BuildTieredTokenParams(usage, claude, session.pricing.UsedTokenVariables())
	}
	request := session.request
	if imageCount != nil {
		request.ImageCount = imageCount
	}
	return session.Settle(ctx, params, request)
}

// settleCNYRequest 结算文本请求，并将准确的人民币金额写入消费日志。
func settleCNYRequest(ctx *gin.Context, info *relaycommon.RelayInfo, usage *dto.Usage, content []*common.Message) {
	billingUsage := effectiveBillingUsage(usage)
	claude := usageSemanticFromUsage(info, billingUsage) == "anthropic"
	amount, trace, err := info.CNYBilling.SettleUsage(context.WithoutCancel(ctx.Request.Context()), billingUsage, claude, info.BillingImageCount)
	if err != nil {
		logger.LogError(ctx, common.LogText("error settling billing: %s", err.Error()))
		return
	}

	prompt, completion := info.GetEstimatePromptTokens(), 0
	if billingUsage != nil {
		prompt, completion = billingUsage.PromptTokens, billingUsage.CompletionTokens
		ObserveChannelAffinityUsageCacheByRelayFormat(ctx, billingUsage, info.GetFinalRequestRelayFormat())
	}
	other := model.NewLogOther()
	other.SetPublic("billing_currency", "CNY")
	other.SetPublic("billing_source", info.CNYBilling.FundingSource())
	other.SetPublic("billing_amount", amount.String())
	other.SetPublic("billing_unit", trace.BillingUnit)
	other.SetPublic("matched_tier", trace.MatchedTier)
	other.SetPublic("request_rules", trace.RequestRules)
	if trace.ImageCount != nil {
		other.SetPublic("image_count", *trace.ImageCount)
	}
	model.RecordConsumeLog(ctx, info.UserId, model.RecordConsumeLogParams{
		ChannelId: info.ChannelId, PromptTokens: prompt, CompletionTokens: completion,
		ModelName: info.GetBillingModelName(), TokenName: ctx.GetString("token_name"), TokenId: info.TokenId,
		UseTimeSeconds: int(time.Since(info.StartTime).Seconds()), IsStream: info.IsStream,
		Group: info.UsingGroup, Other: other, Content: content,
	})
}
