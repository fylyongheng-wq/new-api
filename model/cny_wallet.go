package model

import (
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"gorm.io/gorm"
)

// CNYWallet 保存用户独立的人民币余额，金额单位为一亿分之一元。
type CNYWallet struct {
	ID      int
	UserID  int                   `gorm:"not null;uniqueIndex"`
	Balance billingexpr.CNYAmount `gorm:"not null"`
}

// CNYWalletCharge 保存单笔请求的预扣和最终扣费。Settled 区分未结算与零元结算。
type CNYWalletCharge struct {
	ID                   int
	WalletID             int                   `gorm:"not null;uniqueIndex:idx_cny_charge_request"`
	RequestID            string                `gorm:"size:128;not null;uniqueIndex:idx_cny_charge_request"`
	Reserved             billingexpr.CNYAmount `gorm:"not null"`
	Actual               billingexpr.CNYAmount `gorm:"not null"`
	Settled              bool                  `gorm:"not null"`
	SubscriptionWindowID int                   `gorm:"not null;default:0"`
	ReservedInWallet     billingexpr.CNYAmount `gorm:"not null;default:0"`
	TokenBudgetID        int                   `gorm:"not null;default:0;comment:预扣时绑定的人民币令牌限额"`
}

// ErrInsufficientCNYBalance 表示钱包无法覆盖新增扣款。
var ErrInsufficientCNYBalance = errors.New("insufficient CNY wallet balance")

// ReserveCNYWallet 按请求编号预扣一次，相同请求和金额可以安全重试。
func ReserveCNYWallet(db *gorm.DB, userID int, requestID string, amount billingexpr.CNYAmount) error {
	_, err := updateCNYWalletCharge(db, userID, CNYTokenFunding{}, requestID, amount, false, false, "wallet_only")
	return err
}

// ReserveCNYBalance 按用户偏好选择人民币钱包或套餐，并锁定结算来源。
func ReserveCNYBalance(db *gorm.DB, userID int, token CNYTokenFunding, requestID string, amount billingexpr.CNYAmount, preference string) (string, error) {
	return updateCNYWalletCharge(db, userID, token, requestID, amount, false, false, common.NormalizeBillingPreference(preference))
}

// ExtendCNYReservation 在向上游发送前补足预扣，重试时不会降低原预扣额。
func ExtendCNYReservation(db *gorm.DB, userID int, requestID string, amount billingexpr.CNYAmount) error {
	_, err := updateCNYWalletCharge(db, userID, CNYTokenFunding{}, requestID, amount, false, true, "")
	return err
}

// SettleCNYWallet 将预扣调整为实际费用，退款时传入零，重复结算相同金额不会重复记账。
func SettleCNYWallet(db *gorm.DB, userID int, requestID string, amount billingexpr.CNYAmount) error {
	_, err := updateCNYWalletCharge(db, userID, CNYTokenFunding{}, requestID, amount, true, false, "")
	return err
}

// updateCNYWalletCharge 在同一事务中修改钱包余额和请求扣费记录。
func updateCNYWalletCharge(db *gorm.DB, userID int, token CNYTokenFunding, requestID string, amount billingexpr.CNYAmount, settle, extend bool, preference string) (string, error) {
	if userID <= 0 || requestID == "" || len(requestID) > 128 || amount < 0 {
		return "", fmt.Errorf("invalid CNY wallet charge")
	}

	source := "wallet"
	err := db.Transaction(func(tx *gorm.DB) error {
		var wallet CNYWallet
		if err := lockForUpdate(tx).Where("user_id = ?", userID).Take(&wallet).Error; err != nil {
			return err
		}

		var charge CNYWalletCharge
		err := tx.Where("wallet_id = ? AND request_id = ?", wallet.ID, requestID).Take(&charge).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound) && !settle && !extend:
			charge = CNYWalletCharge{WalletID: wallet.ID, RequestID: requestID, Reserved: amount}
			if token.ID > 0 {
				var budget CNYTokenBudget
				err := tx.Where("token_id = ? AND user_id = ?", token.ID, userID).Take(&budget).Error
				if err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
					return err
				}
				if budget.ID != 0 && budget.Remaining <= 0 {
					return ErrInsufficientCNYTokenBudget
				}
				charge.TokenBudgetID = budget.ID
			}
			if token.Required && charge.TokenBudgetID == 0 {
				return ErrInsufficientCNYTokenBudget
			}
			if preference != "wallet_only" && (preference != "wallet_first" || wallet.Balance < amount) {
				windowID, allowWallet, err := chooseCNYSubscriptionWindow(tx, wallet.ID, amount, time.Now())
				if err != nil {
					return err
				}
				if windowID == 0 && (!allowWallet || preference == "subscription_only") {
					return ErrInsufficientCNYBalance
				}
				charge.SubscriptionWindowID = windowID
			}
		case err != nil:
			return err
		case extend && !charge.Settled && amount <= charge.Reserved:
			return nil
		case extend && charge.Settled:
			return fmt.Errorf("conflicting CNY wallet charge")
		case !settle && charge.Reserved == amount, settle && charge.Settled && charge.Actual == amount:
			if charge.SubscriptionWindowID != 0 {
				source = "subscription"
			}
			return nil
		case (!settle && !extend) || charge.Settled:
			return fmt.Errorf("conflicting CNY wallet charge")
		}

		delta := amount
		if settle || extend {
			delta -= charge.Reserved
		}
		if err := applyCNYTokenBudgetDelta(tx, charge.TokenBudgetID, delta); err != nil {
			return err
		}
		if charge.SubscriptionWindowID != 0 {
			source = "subscription"
			refundWallet := min(max(-delta, 0), charge.ReservedInWallet)
			walletDelta, err := applyCNYSubscriptionDelta(tx, charge.SubscriptionWindowID, delta+refundWallet)
			if err != nil {
				return err
			}
			delta = walletDelta - refundWallet
		}
		if wallet.Balance < 0 || delta > wallet.Balance {
			return ErrInsufficientCNYBalance
		}
		if delta < 0 && wallet.Balance > math.MaxInt64+delta {
			return fmt.Errorf("CNY wallet balance exceeds limit")
		}
		if delta != 0 {
			if err := tx.Model(&wallet).UpdateColumn("balance", wallet.Balance-delta).Error; err != nil {
				return err
			}
		}
		if settle {
			return tx.Model(&charge).Updates(map[string]any{"actual": amount, "settled": true}).Error
		}
		if extend {
			return tx.Model(&charge).Updates(map[string]any{"reserved": amount, "reserved_in_wallet": charge.ReservedInWallet + delta}).Error
		}
		return tx.Create(&charge).Error
	})
	return source, err
}
