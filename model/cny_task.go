package model

import (
	"context"
	"fmt"
	"maps"
	"math"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
)

// CNYTaskPrice 保存任务提交时的单价、预扣用量和记账标识。
type CNYTaskPrice struct {
	RequestID  string
	Expression string
	GroupRatio decimal.Decimal
	Usage      map[string]any
	Estimate   billingexpr.CNYAmount
	Source     string
}

// Amount 使用提交时的价格计算任务费用，缺失的用量沿用预扣值。
func (price *CNYTaskPrice) Amount(actual map[string]any) (billingexpr.CNYAmount, error) {
	pricing, err := billingexpr.CompileCNYExpression(price.Expression, true)
	if err != nil {
		return 0, err
	}
	usage := make(map[string]any, len(price.Usage)+len(actual))
	maps.Copy(usage, price.Usage)
	maps.Copy(usage, actual)
	if raw, exists := usage["image_count"]; exists {
		count, ok := raw.(float64)
		if !ok || count < 1 || count > dto.MaxImageN || math.Trunc(count) != count {
			estimate, hasEstimate := price.Usage["image_count"]
			if _, reported := actual["image_count"]; !reported || !hasEstimate {
				return 0, fmt.Errorf("invalid CNY task image count")
			}
			usage["image_count"] = estimate
		}
	}
	amount, _, err := pricing.Settle(billingexpr.TokenParams{}, billingexpr.RequestInput{Usage: usage}, price.GroupRatio)
	return amount, err
}

// InsertCNYTask 将已完成任务入库并结算，异步任务入库后保留预扣等待轮询。
func (t *Task) InsertCNYTask(ctx context.Context, actual *billingexpr.CNYAmount, omitColumns ...string) error {
	return DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := t.insert(tx, omitColumns...); err != nil {
			return err
		}
		if actual == nil {
			return nil
		}
		return SettleCNYWallet(tx, t.UserId, t.PrivateData.CNYPrice.RequestID, *actual)
	})
}

// FinishCNYTask 将状态变更和钱包结算提交到同一事务，失败时仍可重试。
func (t *Task) FinishCNYTask(ctx context.Context, fromStatus TaskStatus, amount billingexpr.CNYAmount) (bool, error) {
	var won bool
	err := DB.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var err error
		won, err = t.updateWithStatus(tx, fromStatus)
		if err != nil || !won {
			return err
		}
		return SettleCNYWallet(tx, t.UserId, t.PrivateData.CNYPrice.RequestID, amount)
	})
	return won && err == nil, err
}
