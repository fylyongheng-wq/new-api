package common

import (
	"context"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/QuantumNous/new-api/relaykit/dto"
)

// CNYRequestBillingSession 为文本和图片接力请求提供人民币结算和预扣退款。
type CNYRequestBillingSession interface {
	FundingSource() string
	ReserveImage(context.Context, int) error
	SettleUsage(context.Context, *dto.Usage, bool, *int) (billingexpr.CNYAmount, billingexpr.TraceResult, error)
	Refund(context.Context) error
}
