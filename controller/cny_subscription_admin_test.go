package controller

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParseCNYPlanAmount(t *testing.T) {
	cases := []struct {
		name    string
		value   string
		want    int64
		wantErr bool
	}{
		{"whole yuan", "10", 1_000_000_000, false},
		{"two decimals", "0.01", 1_000_000, false},
		{"smallest unit", "0.00000001", 1, false},
		{"nine decimals", "0.000000001", 0, true},
		{"exponent notation", "1e3", 0, true},
		{"empty", "", 0, true},
		{"negative", "-1", 0, true},
		{"too large", "2000000000", 0, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			amount, err := parseCNYPlanAmount(tc.value)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tc.want, int64(amount))
		})
	}
}

func TestBuildCNYPlanValidatesDurationAndReset(t *testing.T) {
	base := cnyPlanRequest{
		Title: "monthly", Price: "99", Budget: "100",
		DurationUnit: "month", DurationValue: 1, ResetPeriod: "monthly",
	}

	plan, err := buildCNYPlan(base)
	require.NoError(t, err)
	assert.Equal(t, "month", plan.DurationUnit)
	assert.Equal(t, int64(9_900_000_000), int64(plan.Price))

	missingTitle := base
	missingTitle.Title = " "
	_, err = buildCNYPlan(missingTitle)
	assert.Error(t, err)

	unknownUnit := base
	unknownUnit.DurationUnit = "week"
	_, err = buildCNYPlan(unknownUnit)
	assert.Error(t, err)

	customWithoutSeconds := base
	customWithoutSeconds.DurationUnit = "custom"
	_, err = buildCNYPlan(customWithoutSeconds)
	assert.Error(t, err)

	customResetWithoutSeconds := base
	customResetWithoutSeconds.ResetPeriod = "custom"
	_, err = buildCNYPlan(customResetWithoutSeconds)
	assert.Error(t, err)
}
