package billingexpr

import (
	"fmt"
	"math/big"

	"github.com/shopspring/decimal"
)

// CNYAmount 以人民币一亿分之一元为单位存储金额。
type CNYAmount int64

// String 返回精确到八位小数的人民币金额。
func (amount CNYAmount) String() string {
	return decimal.New(int64(amount), -8).StringFixed(8)
}

// SettleCNY 将以人民币求值的费用直接结算为人民币。
// 普通计费表达式的结果以每百万 Token 的价格为基准，
// 其中 fixed() 已在求值时按相同尺度放大。任务表达式直接返回元。
func SettleCNY(cost, groupRatio decimal.Decimal, taskUsage bool) (CNYAmount, error) {
	return settleCNYRat(cost.Rat(), groupRatio.Rat(), taskUsage)
}

// settleCNYRat 在精确计算完成后按人民币最小单位舍入一次。
func settleCNYRat(cost, groupRatio *big.Rat, taskUsage bool) (CNYAmount, error) {
	if cost.Sign() < 0 || groupRatio.Sign() < 0 {
		return 0, fmt.Errorf("CNY cost and group ratio must be non-negative")
	}

	scale := int64(100_000_000)
	if !taskUsage {
		scale = 100
	}
	units := new(big.Rat).Mul(cost, groupRatio)
	units.Mul(units, big.NewRat(scale, 1))
	units.Add(units, big.NewRat(1, 2))
	rounded := new(big.Int).Quo(units.Num(), units.Denom())
	if !rounded.IsInt64() {
		return 0, fmt.Errorf("CNY amount exceeds settlement limit")
	}
	return CNYAmount(rounded.Int64()), nil
}
