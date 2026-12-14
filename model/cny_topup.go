package model

import (
	"fmt"
	"math"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// CNYTopUp 保存人民币订单。Amount 以一亿分之一元记录已确认的应付金额。
type CNYTopUp struct {
	ID            int
	UserID        int                   `gorm:"not null;index"`
	TradeNo       string                `gorm:"size:128;not null;uniqueIndex"`
	Amount        billingexpr.CNYAmount `gorm:"not null"`
	PaymentMethod string                `gorm:"size:50;not null"`
	Status        string                `gorm:"size:24;not null"`
	CreatedAt     int64
	CompletedAt   int64
}

// CreateCNYTopUp 保存待支付的人民币订单。支付网关以分为最小单位。
func CreateCNYTopUp(db *gorm.DB, userID int, tradeNo, paymentMethod string, amount billingexpr.CNYAmount) error {
	if userID <= 0 || tradeNo == "" || len(tradeNo) > 128 || paymentMethod == "" || len(paymentMethod) > 50 ||
		amount <= 0 || amount%1_000_000 != 0 {
		return fmt.Errorf("invalid CNY top-up order")
	}
	return db.Create(&CNYTopUp{
		UserID: userID, TradeNo: tradeNo, Amount: amount,
		PaymentMethod: paymentMethod, Status: common.TopUpStatusPending,
	}).Error
}

// CreditCNYTopUp 核对已验签回调的实付金额，并在同一事务中更新余额和订单。
func CreditCNYTopUp(db *gorm.DB, tradeNo, paymentMethod string, paid billingexpr.CNYAmount) error {
	return db.Transaction(func(tx *gorm.DB) error {
		var order CNYTopUp
		if err := lockForUpdate(tx).Where("trade_no = ?", tradeNo).Take(&order).Error; err != nil {
			return err
		}
		if order.PaymentMethod != paymentMethod {
			return ErrPaymentMethodMismatch
		}
		if order.Amount != paid || paid <= 0 {
			return fmt.Errorf("CNY top-up payment amount does not match order")
		}
		switch order.Status {
		case common.TopUpStatusSuccess:
			return nil
		case common.TopUpStatusPending:
		default:
			return ErrTopUpStatusInvalid
		}

		wallet := CNYWallet{UserID: order.UserID}
		if err := tx.Clauses(clause.OnConflict{
			Columns:   []clause.Column{{Name: "user_id"}},
			DoNothing: true,
		}).Create(&wallet).Error; err != nil {
			return err
		}
		credit := tx.Model(&CNYWallet{}).
			Where("user_id = ? AND balance >= 0 AND balance <= ?", order.UserID, math.MaxInt64-int64(paid)).
			UpdateColumn("balance", gorm.Expr("balance + ?", paid))
		if credit.Error != nil {
			return credit.Error
		}
		if credit.RowsAffected != 1 {
			return fmt.Errorf("CNY wallet balance exceeds limit")
		}
		return tx.Model(&order).Updates(map[string]any{
			"status": common.TopUpStatusSuccess, "completed_at": common.GetTimestamp(),
		}).Error
	})
}
