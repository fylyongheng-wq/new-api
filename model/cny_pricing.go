package model

import (
	"fmt"
	"sort"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
)

// 人民币价格配置项把模型名映射到计费表达式，表达式结果以人民币元计价。
const (
	CNYChatPricesOption  = "billing_setting.cny_chat_prices"
	CNYImagePricesOption = "billing_setting.cny_image_prices"
	CNYTaskPricesOption  = "billing_setting.cny_task_prices"
)

// IsCNYPricingOption 判断配置项是否保存人民币价格。
func IsCNYPricingOption(key string) bool {
	switch key {
	case CNYChatPricesOption, CNYImagePricesOption, CNYTaskPricesOption:
		return true
	default:
		return false
	}
}

// ParseCNYPrices 解析人民币价格配置，返回模型名到表达式的映射。
func ParseCNYPrices(raw string) (map[string]string, error) {
	prices := make(map[string]string)
	if strings.TrimSpace(raw) == "" {
		return prices, nil
	}
	if err := common.UnmarshalJsonStr(raw, &prices); err != nil {
		return nil, fmt.Errorf("CNY prices must be a JSON object mapping models to expressions: %w", err)
	}
	if prices == nil {
		return make(map[string]string), nil
	}
	return prices, nil
}

// ValidateCNYPrices 校验每个模型的人民币价格表达式都能编译，避免运行时才发现配置错误。
func ValidateCNYPrices(key, raw string) error {
	prices, err := ParseCNYPrices(raw)
	if err != nil {
		return err
	}
	taskUsage := key == CNYTaskPricesOption
	models := make([]string, 0, len(prices))
	for modelName := range prices {
		models = append(models, modelName)
	}
	sort.Strings(models)
	for _, modelName := range models {
		if strings.TrimSpace(modelName) == "" {
			return fmt.Errorf("CNY price model name cannot be empty")
		}
		expression := strings.TrimSpace(prices[modelName])
		if expression == "" {
			return fmt.Errorf("CNY price for model %s cannot be empty", modelName)
		}
		if _, err := billingexpr.CompileCNYExpression(expression, taskUsage); err != nil {
			return fmt.Errorf("invalid CNY price for model %s: %w", modelName, err)
		}
	}
	return nil
}

// GetCNYPricesCopy 返回当前生效的人民币价格，配置损坏时按未配置处理。
func GetCNYPricesCopy(key string) map[string]string {
	common.OptionMapRWMutex.RLock()
	raw := common.OptionMap[key]
	common.OptionMapRWMutex.RUnlock()
	prices, err := ParseCNYPrices(raw)
	if err != nil {
		common.SysError(common.LogText("invalid CNY price option %s: %s", key, err.Error()))
		return map[string]string{}
	}
	return prices
}
