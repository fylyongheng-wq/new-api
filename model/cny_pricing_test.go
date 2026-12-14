package model

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidateCNYPrices(t *testing.T) {
	cases := []struct {
		name    string
		key     string
		raw     string
		wantErr bool
	}{
		{"empty configuration is allowed", CNYChatPricesOption, "", false},
		{"valid chat expression", CNYChatPricesOption, `{"gpt-4o":"p * 0.002 + c * 0.008"}`, false},
		{"valid image expression", CNYImagePricesOption, `{"dall-e-3":"0.4 * image_count"}`, false},
		{"task expression rejects fixed pricing", CNYTaskPricesOption, `{"veo":"fixed(1)"}`, true},
		{"broken expression", CNYChatPricesOption, `{"gpt-4o":"p *"}`, true},
		{"empty model name", CNYChatPricesOption, `{"":"p"}`, true},
		{"empty expression", CNYChatPricesOption, `{"gpt-4o":"  "}`, true},
		{"array payload", CNYChatPricesOption, `[]`, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateCNYPrices(tc.key, tc.raw)
			if tc.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestGetCNYPricesCopyIgnoresBrokenConfiguration(t *testing.T) {
	common.OptionMapRWMutex.Lock()
	previousMap := common.OptionMap
	common.OptionMap = map[string]string{}
	common.OptionMapRWMutex.Unlock()
	t.Cleanup(func() {
		common.OptionMapRWMutex.Lock()
		common.OptionMap = previousMap
		common.OptionMapRWMutex.Unlock()
	})

	setOption := func(value string) {
		common.OptionMapRWMutex.Lock()
		common.OptionMap[CNYChatPricesOption] = value
		common.OptionMapRWMutex.Unlock()
	}

	setOption(`{"gpt-4o":"p * 0.002"}`)
	assert.Equal(t, map[string]string{"gpt-4o": "p * 0.002"}, GetCNYPricesCopy(CNYChatPricesOption))

	setOption(`not json`)
	assert.Empty(t, GetCNYPricesCopy(CNYChatPricesOption))
}
