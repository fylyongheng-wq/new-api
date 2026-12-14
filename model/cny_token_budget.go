package model

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CNYTokenBudget 保存 API 令牌独立于旧点数的人民币剩余额度。
type CNYTokenBudget struct {
	ID                  int                   `gorm:"comment:人民币令牌限额编号"`
	TokenID             int                   `gorm:"not null;uniqueIndex;comment:API令牌编号"`
	UserID              int                   `gorm:"not null;comment:令牌所属用户编号"`
	Remaining           billingexpr.CNYAmount `gorm:"not null;comment:剩余金额单位为一亿分之一元"`
	MigratedLegacyQuota *int64                `gorm:"comment:迁移时核对的旧令牌余额"`
}

// CNYTokenFunding 指定请求使用的令牌，以及是否必须配置人民币限额。
type CNYTokenFunding struct {
	ID       int
	Required bool
}

// ErrInsufficientCNYTokenBudget 表示人民币 API 令牌限额不足。
var ErrInsufficientCNYTokenBudget = errors.New("insufficient CNY token budget")

// applyCNYTokenBudgetDelta 在同一计费事务内更新预扣或结算差额。
func applyCNYTokenBudgetDelta(tx *gorm.DB, id int, delta billingexpr.CNYAmount) error {
	if id == 0 || delta == 0 {
		return nil
	}
	var budget CNYTokenBudget
	if err := lockForUpdate(tx).Take(&budget, id).Error; err != nil {
		return err
	}
	if budget.Remaining < 0 || delta > budget.Remaining {
		return ErrInsufficientCNYTokenBudget
	}
	if delta < 0 && budget.Remaining > math.MaxInt64+delta {
		return fmt.Errorf("CNY token balance exceeds limit")
	}
	return tx.Model(&budget).UpdateColumn("remaining", budget.Remaining-delta).Error
}

// ParseCNYAmount 将最多八位小数的人民币字符串无损转换为整数记账单位。
func ParseCNYAmount(value string) (billingexpr.CNYAmount, error) {
	if len(value) == 0 || len(value) > 21 || strings.ContainsAny(value, "eE+-") {
		return 0, common.NewMessage("Enter a valid CNY amount with up to 8 decimal places")
	}
	d, err := decimal.NewFromString(value)
	if err != nil || d.IsNegative() || d.Exponent() < -8 || d.Exponent() > 0 || d.Shift(8).GreaterThan(decimal.NewFromInt(math.MaxInt64)) {
		return 0, common.NewMessage("Enter a valid CNY amount with up to 8 decimal places")
	}
	return billingexpr.CNYAmount(d.Shift(8).IntPart()), nil
}

// SaveCNYToken 在同一事务内保存令牌及其人民币限额，保留已有扣费记录引用。
func SaveCNYToken(token *Token, amount *billingexpr.CNYAmount) error {
	return DB.Transaction(func(tx *gorm.DB) error {
		if token.Id == 0 {
			if err := tx.Create(token).Error; err != nil {
				return err
			}
		} else if err := token.update(tx); err != nil {
			return err
		}
		if token.UnlimitedQuota || amount == nil {
			return nil
		}
		budget := CNYTokenBudget{TokenID: token.Id, UserID: token.UserId, Remaining: *amount}
		return tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "token_id"}},
			DoUpdates: clause.AssignmentColumns([]string{"remaining"}),
		}).Create(&budget).Error
	})
}

// CNYTokenBalances 返回同一用户指定令牌的人民币剩余额度。
func CNYTokenBalances(userID int, ids []int) (map[int]string, error) {
	var budgets []CNYTokenBudget
	if len(ids) > 0 {
		if err := DB.Where("user_id = ? AND token_id IN ?", userID, ids).Find(&budgets).Error; err != nil {
			return nil, err
		}
	}
	result := make(map[int]string, len(budgets))
	for _, budget := range budgets {
		result[budget.TokenID] = budget.Remaining.String()
	}
	return result, nil
}
