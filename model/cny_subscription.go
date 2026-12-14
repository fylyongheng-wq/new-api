package model

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"gorm.io/gorm"
)

// CNYSubscriptionPlan 保存直接以人民币计价的套餐。
type CNYSubscriptionPlan struct {
	ID                int                   `gorm:"comment:人民币套餐编号"`
	Title             string                `gorm:"size:128;not null;comment:套餐名称"`
	Price             billingexpr.CNYAmount `gorm:"not null;comment:购买价单位为一亿分之一元"`
	Budget            billingexpr.CNYAmount `gorm:"not null;comment:账期可用金额单位为一亿分之一元"`
	DurationUnit      string                `gorm:"size:16;not null;comment:套餐有效期单位"`
	DurationValue     int                   `gorm:"not null;comment:套餐有效期数量"`
	CustomSeconds     int64                 `gorm:"not null;comment:自定义有效期秒数"`
	ResetPeriod       string                `gorm:"size:16;not null;comment:账期重置周期"`
	ResetSeconds      int64                 `gorm:"not null;comment:自定义账期秒数"`
	Enabled           bool                  `gorm:"not null;comment:是否可购买"`
	MaxPurchases      int                   `gorm:"not null;comment:每账户购买数量上限"`
	AllowWalletExcess bool                  `gorm:"not null;comment:是否允许使用钱包承担超额费用"`
}

// CNYSubscription 冻结已购套餐的有效期、账期和人民币额度。
type CNYSubscription struct {
	ID                int
	WalletID          int                   `gorm:"not null;uniqueIndex:idx_cny_sub_order;index:idx_cny_sub_active"`
	OrderID           string                `gorm:"size:128;not null;uniqueIndex:idx_cny_sub_order"`
	PlanID            int                   `gorm:"not null;index"`
	Price             billingexpr.CNYAmount `gorm:"not null"`
	Budget            billingexpr.CNYAmount `gorm:"not null"`
	StartAt           int64                 `gorm:"not null"`
	EndAt             int64                 `gorm:"not null;index:idx_cny_sub_active"`
	ResetPeriod       string                `gorm:"size:16;not null"`
	ResetSeconds      int64                 `gorm:"not null"`
	ResetAnchor       int64                 `gorm:"not null;default:0;comment:迁入自定义周期的重置时间基准"`
	AllowWalletExcess bool                  `gorm:"not null"`
}

// CNYSubscriptionWindow 将每个账期的用量单独保存，迟到的结算仍回到预扣账期。
type CNYSubscriptionWindow struct {
	ID             int
	SubscriptionID int                   `gorm:"not null;uniqueIndex:idx_cny_sub_window"`
	StartAt        int64                 `gorm:"not null;uniqueIndex:idx_cny_sub_window"`
	Spent          billingexpr.CNYAmount `gorm:"not null"`
}

// PurchaseCNYSubscription 从人民币余额扣款并创建套餐，重复订单只扣款一次。
func PurchaseCNYSubscription(db *gorm.DB, userID, planID int, orderID string) error {
	if userID <= 0 || planID <= 0 || orderID == "" || len(orderID) > 128 || strings.HasPrefix(orderID, "legacy-entitlement:") {
		return fmt.Errorf("invalid CNY subscription purchase")
	}
	return db.Transaction(func(tx *gorm.DB) error {
		var wallet CNYWallet
		if err := lockForUpdate(tx).Where("user_id = ?", userID).Take(&wallet).Error; err != nil {
			return err
		}
		var existing CNYSubscription
		err := tx.Where("wallet_id = ? AND order_id = ?", wallet.ID, orderID).Take(&existing).Error
		if err == nil {
			if existing.PlanID == planID {
				return nil
			}
			return fmt.Errorf("conflicting CNY subscription order")
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		var plan CNYSubscriptionPlan
		if err := tx.Where("id = ? AND enabled = ?", planID, true).Take(&plan).Error; err != nil {
			return err
		}
		if plan.Price < 0 || plan.Budget < 0 || plan.MaxPurchases < 0 ||
			plan.DurationValue > 100_000 || plan.CustomSeconds > 3_153_600_000 ||
			plan.ResetSeconds < 0 || plan.ResetSeconds > 3_153_600_000 {
			return fmt.Errorf("invalid CNY subscription plan")
		}
		if plan.MaxPurchases > 0 {
			var purchased int64
			if err := tx.Model(&CNYSubscription{}).Where("wallet_id = ? AND plan_id = ?", wallet.ID, plan.ID).Count(&purchased).Error; err != nil {
				return err
			}
			if purchased >= int64(plan.MaxPurchases) {
				return common.NewMessage("Purchase limit for this plan has been reached")
			}
		}
		if wallet.Balance < plan.Price {
			return ErrInsufficientCNYBalance
		}
		now := time.Now()
		endAt, err := calcPlanEndTime(now, &SubscriptionPlan{
			DurationUnit: plan.DurationUnit, DurationValue: plan.DurationValue, CustomSeconds: plan.CustomSeconds,
		})
		if err != nil {
			return err
		}
		if endAt <= now.Unix() {
			return fmt.Errorf("invalid CNY subscription duration")
		}
		if plan.Price != 0 {
			if err := tx.Model(&wallet).UpdateColumn("balance", wallet.Balance-plan.Price).Error; err != nil {
				return err
			}
		}
		return tx.Create(&CNYSubscription{
			WalletID: wallet.ID, OrderID: orderID, PlanID: plan.ID, Price: plan.Price, Budget: plan.Budget,
			StartAt: now.Unix(), EndAt: endAt, ResetPeriod: NormalizeResetPeriod(plan.ResetPeriod),
			ResetSeconds: plan.ResetSeconds, AllowWalletExcess: plan.AllowWalletExcess,
		}).Error
	})
}

// cnySubscriptionWindowStart 计算当前账期的起点，无需遍历已错过的账期。
func cnySubscriptionWindowStart(subscription CNYSubscription, now time.Time) int64 {
	var start time.Time
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	switch subscription.ResetPeriod {
	case SubscriptionResetDaily:
		start = today
	case SubscriptionResetWeekly:
		start = today.AddDate(0, 0, -(int(today.Weekday())+6)%7)
	case SubscriptionResetMonthly:
		start = time.Date(y, m, 1, 0, 0, 0, 0, now.Location())
	case SubscriptionResetCustom:
		if subscription.ResetSeconds > 0 {
			anchor := max(subscription.StartAt, subscription.ResetAnchor)
			return now.Unix() - (now.Unix()-anchor)%subscription.ResetSeconds
		}
	}
	return max(subscription.StartAt, start.Unix())
}

// chooseCNYSubscriptionWindow 选择最早到期且能覆盖预扣的人民币套餐账期。
// 调用者持有钱包行锁，同一钱包的购买、预扣和结算不会并行更改账期。
func chooseCNYSubscriptionWindow(tx *gorm.DB, walletID int, amount billingexpr.CNYAmount, now time.Time) (int, bool, error) {
	var subscriptions []CNYSubscription
	if err := tx.Where("wallet_id = ? AND start_at <= ? AND end_at > ?", walletID, now.Unix(), now.Unix()).
		Order("end_at, id").Find(&subscriptions).Error; err != nil {
		return 0, false, err
	}
	allowWallet := len(subscriptions) == 0
	for _, sub := range subscriptions {
		allowWallet = allowWallet || sub.AllowWalletExcess
		start := cnySubscriptionWindowStart(sub, now)
		var window CNYSubscriptionWindow
		err := tx.Where("subscription_id = ? AND start_at = ?", sub.ID, start).Take(&window).Error
		if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			return 0, false, err
		}
		limit := sub.Budget
		if limit == 0 {
			limit = math.MaxInt64
		}
		if window.Spent < 0 || window.Spent > limit || amount > limit-window.Spent {
			continue
		}
		if window.ID == 0 {
			window = CNYSubscriptionWindow{SubscriptionID: sub.ID, StartAt: start}
			if err := tx.Create(&window).Error; err != nil {
				return 0, false, err
			}
		}
		return window.ID, true, nil
	}
	return 0, allowWallet, nil
}

// applyCNYSubscriptionDelta 向原账期记账，并返回允许由钱包承担的超额费用。
func applyCNYSubscriptionDelta(tx *gorm.DB, windowID int, delta billingexpr.CNYAmount) (billingexpr.CNYAmount, error) {
	var window CNYSubscriptionWindow
	if err := tx.Take(&window, windowID).Error; err != nil {
		return 0, err
	}
	var sub CNYSubscription
	if err := tx.Take(&sub, window.SubscriptionID).Error; err != nil {
		return 0, err
	}
	limit := sub.Budget
	if limit == 0 {
		limit = math.MaxInt64
	}
	if window.Spent < 0 || window.Spent > limit || delta < -window.Spent {
		return 0, fmt.Errorf("invalid CNY subscription balance")
	}
	applied := min(delta, limit-window.Spent)
	walletDelta := delta - applied
	if walletDelta > 0 && !sub.AllowWalletExcess {
		return 0, ErrInsufficientCNYBalance
	}
	if applied != 0 {
		if err := tx.Model(&window).UpdateColumn("spent", window.Spent+applied).Error; err != nil {
			return 0, err
		}
	}
	return walletDelta, nil
}
