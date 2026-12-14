package model

import (
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
)

// CNYSubscriptionMigrationEntry 保存可核对的旧订阅权益与迁移金额。
type CNYSubscriptionMigrationEntry struct {
	ID                int    `json:"id"`
	UserID            int    `json:"user_id"`
	PlanID            int    `json:"plan_id"`
	LegacyTotal       int64  `json:"legacy_total"`
	LegacyUsed        int64  `json:"legacy_used"`
	StartAt           int64  `json:"start_at"`
	EndAt             int64  `json:"end_at"`
	LastReset         int64  `json:"last_reset"`
	NextReset         int64  `json:"next_reset"`
	ResetPeriod       string `json:"reset_period"`
	ResetSeconds      int64  `json:"reset_seconds"`
	AllowWalletExcess bool   `json:"allow_wallet_excess"`
	Budget            string `json:"budget_cny"`
	Spent             string `json:"spent_cny"`
	WindowStart       int64  `json:"window_start"`
	Blocked           string `json:"blocked,omitempty"`
}

// activeLegacySubscriptions 只迁移仍有效且账户存在的旧订阅。
func activeLegacySubscriptions(db *gorm.DB, now time.Time) *gorm.DB {
	return db.Model(&UserSubscription{}).Where("status = ? AND end_time > ?", "active", now.Unix()).
		Where("user_id IN (?)", db.Session(&gorm.Session{NewDB: true}).Model(&User{}).Select("id"))
}

// previewCNYSubscription 冻结现有权益，已到重置时间的账期从零用量开始。
func previewCNYSubscription(db *gorm.DB, sub UserSubscription, now time.Time) (CNYSubscriptionMigrationEntry, error) {
	entry := CNYSubscriptionMigrationEntry{
		ID: sub.Id, UserID: sub.UserId, PlanID: sub.PlanId, LegacyTotal: sub.AmountTotal, LegacyUsed: sub.AmountUsed,
		StartAt: sub.StartTime, EndAt: sub.EndTime, LastReset: sub.LastResetTime, NextReset: sub.NextResetTime,
		AllowWalletExcess: sub.AllowWalletOverflow,
	}
	var plan SubscriptionPlan
	if err := db.Take(&plan, sub.PlanId).Error; err != nil {
		return entry, err
	}
	entry.ResetPeriod = NormalizeResetPeriod(plan.QuotaResetPeriod)
	if entry.ResetPeriod == SubscriptionResetCustom {
		entry.ResetSeconds = plan.QuotaResetCustomSeconds
	}
	budget, budgetErr := PreviewCNYWalletMigration(entry.LegacyTotal)
	spent, spentErr := PreviewCNYWalletMigration(entry.LegacyUsed)
	if budgetErr != nil || spentErr != nil || (budget > 0 && spent > budget) || entry.StartAt <= 0 || entry.EndAt <= entry.StartAt ||
		(entry.ResetPeriod == SubscriptionResetCustom && (entry.ResetSeconds <= 0 || entry.ResetSeconds > 3_153_600_000)) {
		entry.Blocked = "invalid legacy subscription entitlement"
		return entry, nil
	}
	native := CNYSubscription{StartAt: entry.StartAt, ResetPeriod: entry.ResetPeriod,
		ResetSeconds: entry.ResetSeconds, ResetAnchor: max(entry.StartAt, entry.LastReset)}
	entry.WindowStart = cnySubscriptionWindowStart(native, now)
	if entry.ResetPeriod != SubscriptionResetNever {
		next := entry.NextReset
		if next == 0 {
			next = calcNextResetTime(time.Unix(native.ResetAnchor, 0), &plan, entry.EndAt)
		}
		if next > 0 && next <= now.Unix() {
			spent = 0
		}
	}
	entry.Budget, entry.Spent = budget.String(), spent.String()
	return entry, nil
}

// buildCNYSubscriptionMigrations 读取订阅及其当前账期，供批量迁移前审核。
func buildCNYSubscriptionMigrations(db *gorm.DB, now time.Time) ([]CNYSubscriptionMigrationEntry, error) {
	result := []CNYSubscriptionMigrationEntry{}
	var subs []UserSubscription
	err := activeLegacySubscriptions(db, now).Order("id").FindInBatches(&subs, 500, func(_ *gorm.DB, _ int) error {
		for _, sub := range subs {
			entry, err := previewCNYSubscription(db, sub, now)
			if err != nil {
				return err
			}
			result = append(result, entry)
		}
		return nil
	}).Error
	return result, err
}

// applyCNYSubscriptionMigrations 核对整批存量订阅，并为每笔旧权益仅创建一次人民币权益。
func applyCNYSubscriptionMigrations(tx *gorm.DB, entries []CNYSubscriptionMigrationEntry, accounts map[int]bool, now time.Time) error {
	var count int64
	if err := activeLegacySubscriptions(tx, now).Count(&count).Error; err != nil {
		return err
	}
	if count != int64(len(entries)) {
		return fmt.Errorf("active subscription count changed after migration preview")
	}
	lastID := 0
	for _, entry := range entries {
		if entry.ID <= lastID || !accounts[entry.UserID] || entry.Blocked != "" {
			return fmt.Errorf("invalid or blocked migration subscription %d", entry.ID)
		}
		lastID = entry.ID
		var legacy UserSubscription
		if err := lockForUpdate(activeLegacySubscriptions(tx, now)).Take(&legacy, entry.ID).Error; err != nil {
			return err
		}
		if legacy.UserId != entry.UserID {
			return fmt.Errorf("legacy subscription %d changed owner after migration preview", entry.ID)
		}
		var wallet CNYWallet
		if err := lockForUpdate(tx).Where("user_id = ?", entry.UserID).Take(&wallet).Error; err != nil {
			return err
		}
		orderID := fmt.Sprintf("legacy-entitlement:%d", entry.ID)
		var existing CNYSubscription
		err := tx.Where("wallet_id = ? AND order_id = ?", wallet.ID, orderID).Take(&existing).Error
		if err == nil {
			continue
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return err
		}
		current, err := previewCNYSubscription(tx, legacy, now)
		if err != nil {
			return err
		}
		if current != entry {
			return fmt.Errorf("legacy subscription %d changed after migration preview", entry.ID)
		}
		budget, err := ParseCNYAmount(entry.Budget)
		if err != nil {
			return err
		}
		spent, err := ParseCNYAmount(entry.Spent)
		if err != nil {
			return err
		}
		sub := CNYSubscription{WalletID: wallet.ID, OrderID: orderID, Budget: budget,
			StartAt: entry.StartAt, EndAt: entry.EndAt, ResetPeriod: entry.ResetPeriod,
			ResetSeconds: entry.ResetSeconds, ResetAnchor: max(entry.StartAt, entry.LastReset), AllowWalletExcess: entry.AllowWalletExcess}
		if err := tx.Create(&sub).Error; err != nil {
			return err
		}
		if spent > 0 {
			window := CNYSubscriptionWindow{SubscriptionID: sub.ID, StartAt: entry.WindowStart, Spent: spent}
			if err := tx.Create(&window).Error; err != nil {
				return err
			}
		}
	}
	return nil
}
