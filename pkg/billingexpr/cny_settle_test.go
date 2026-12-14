package billingexpr_test

import (
	"testing"

	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSettleCNY 验证人民币结算精度、计价单位和金额边界。
func TestSettleCNY(t *testing.T) {
	cases := []struct {
		name      string
		cost      string
		ratio     string
		taskUsage bool
		want      string
	}{
		{name: "tokens with discount", cost: "2000", ratio: "0.5", want: "0.00100000"},
		{name: "task", cost: "0.00312441", ratio: "1", taskUsage: true, want: "0.00312441"},
		{name: "below half unit", cost: "0.0049999999", ratio: "1", want: "0.00000000"},
		{name: "half unit", cost: "0.005", ratio: "1", want: "0.00000001"},
		{name: "maximum", cost: "92233720368.54775807", ratio: "1", taskUsage: true, want: "92233720368.54775807"},
		{name: "overflow", cost: "92233720368.547758075", ratio: "1", taskUsage: true},
		{name: "negative cost", cost: "-0.001", ratio: "1"},
		{name: "negative ratio", cost: "0", ratio: "-1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cost, err := decimal.NewFromString(tc.cost)
			require.NoError(t, err)
			ratio, err := decimal.NewFromString(tc.ratio)
			require.NoError(t, err)
			amount, err := billingexpr.SettleCNY(cost, ratio, tc.taskUsage)
			if tc.want == "" {
				require.Error(t, err)
				assert.Zero(t, amount)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, amount.String())
		})
	}
}

// TestCNYExpression 验证人民币公式的分支、折扣以及舍入边界。
func TestCNYExpression(t *testing.T) {
	cases := []struct {
		expression string
		task       bool
		want       string
		tier       string
	}{
		{`(header("x-tier") == "discount" ? tier("优惠", p * 2.00000000) : tier("base", p * 3)) * 0.5`, false, "0.00100000", "优惠"},
		{`tier("fixed", fixed(0.004999999999999999))`, false, "0.00500000", "fixed"},
		{`tier("fixed", fixed(0.000000004999999999999999999999))`, false, "0.00000000", "fixed"},
		{`tier("fixed", fixed(0.000000005))`, false, "0.00000001", "fixed"},
		{`tier("task", u("seconds") * 0.1 / 3)`, true, "0.10000000", "task"},
	}
	for _, tc := range cases {
		t.Run(tc.expression, func(t *testing.T) {
			pricing, err := billingexpr.CompileCNYExpression(tc.expression, tc.task)
			require.NoError(t, err)
			request := billingexpr.RequestInput{
				Headers: map[string]string{"X-Tier": "discount"},
				Usage:   map[string]any{"seconds": float64(3)},
			}
			amount, trace, err := pricing.Settle(billingexpr.TokenParams{P: 1000}, request, decimal.NewFromInt(1))
			require.NoError(t, err)
			assert.Equal(t, tc.want, amount.String())
			assert.Equal(t, tc.tier, trace.MatchedTier)
		})
	}

	pricing, err := billingexpr.CompileCNYExpression(`tier("base", p * 2) * ((header("x-tier") == "discount" || header("x-other") == "yes") ? 0.5 : 1)`, false)
	require.NoError(t, err)
	params := billingexpr.TokenParams{P: 1000}
	amount, trace, err := pricing.Settle(params, billingexpr.RequestInput{Headers: map[string]string{"X-Other": "yes"}}, decimal.NewFromInt(1))
	require.NoError(t, err)
	require.Len(t, trace.RequestRules, 1)
	assert.True(t, trace.RequestRules[0].Matched)
	assert.Equal(t, "0.00100000", amount.String())

	amount, trace, err = pricing.Settle(params, billingexpr.RequestInput{}, decimal.NewFromInt(1))
	require.NoError(t, err)
	require.Len(t, trace.RequestRules, 1)
	assert.False(t, trace.RequestRules[0].Matched)
	assert.Equal(t, "0.00200000", amount.String())
}
