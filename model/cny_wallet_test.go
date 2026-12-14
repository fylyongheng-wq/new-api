package model

import (
	"os"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/mysql"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// TestCNYWalletSettlement 验证预扣、补扣、退款和请求重试的账本一致性。
func TestCNYWalletSettlement(t *testing.T) {
	databases := []struct {
		dialect common.DatabaseType
		driver  gorm.Dialector
	}{
		{common.DatabaseTypeSQLite, sqlite.Open(":memory:")},
	}
	if dsn := os.Getenv("NEW_API_CNY_TEST_MYSQL_DSN"); dsn != "" {
		databases = append(databases, struct {
			dialect common.DatabaseType
			driver  gorm.Dialector
		}{common.DatabaseTypeMySQL, mysql.Open(dsn)})
	}
	if dsn := os.Getenv("NEW_API_CNY_TEST_POSTGRES_DSN"); dsn != "" {
		databases = append(databases, struct {
			dialect common.DatabaseType
			driver  gorm.Dialector
		}{common.DatabaseTypePostgreSQL, postgres.Open(dsn)})
	}
	for _, database := range databases {
		t.Run(database.driver.Name(), func(t *testing.T) {
			common.SetDatabaseTypes(database.dialect, database.dialect)
			t.Cleanup(func() { common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite) })
			db, err := gorm.Open(database.driver, &gorm.Config{})
			require.NoError(t, err)
			pool, err := db.DB()
			require.NoError(t, err)
			pool.SetMaxOpenConns(1)
			t.Cleanup(func() { assert.NoError(t, pool.Close()) })
			for range 2 {
				require.NoError(t, db.AutoMigrate(&CNYWallet{}, &CNYWalletCharge{}, &CNYTopUp{}, &CNYSubscriptionPlan{}, &CNYSubscription{}, &CNYSubscriptionWindow{}, &CNYWalletMigration{}, &CNYTokenBudget{}))
			}

			if database.dialect == common.DatabaseTypePostgreSQL {
				t.Run("existing CNY subscriptions survive schema upgrade", func(t *testing.T) {
					require.NoError(t, db.Migrator().DropColumn(&CNYSubscription{}, "reset_anchor"))
					before := CNYSubscription{WalletID: 88, OrderID: "already-purchased", Budget: 30_000_001}
					require.NoError(t, db.Omit("ResetAnchor").Create(&before).Error)
					for range 2 {
						require.NoError(t, db.AutoMigrate(&CNYSubscription{}))
					}
					var after CNYSubscription
					require.NoError(t, db.Take(&after, before.ID).Error)
					assert.Equal(t, before.Budget, after.Budget)
					assert.Zero(t, after.ResetAnchor)
					require.Error(t, db.Create(&CNYSubscription{WalletID: before.WalletID, OrderID: before.OrderID}).Error)
				})
			}
			wallet := CNYWallet{UserID: 1, Balance: 100}
			require.NoError(t, db.Create(&wallet).Error)
			require.NoError(t, ReserveCNYWallet(db, 1, "request-a", 40))
			require.NoError(t, ReserveCNYWallet(db, 1, "request-a", 40))
			require.ErrorIs(t, SettleCNYWallet(db, 1, "request-a", 101), ErrInsufficientCNYBalance)
			require.NoError(t, SettleCNYWallet(db, 1, "request-a", 50))
			require.NoError(t, SettleCNYWallet(db, 1, "request-a", 50))
			require.Error(t, SettleCNYWallet(db, 1, "request-a", 51))
			require.NoError(t, ReserveCNYWallet(db, 1, "request-b", 20))
			require.NoError(t, SettleCNYWallet(db, 1, "request-b", 0))
			require.NoError(t, SettleCNYWallet(db, 1, "request-b", 0))
			require.NoError(t, db.First(&wallet, wallet.ID).Error)
			assert.Equal(t, billingexpr.CNYAmount(50), wallet.Balance)
			var count int64
			require.NoError(t, db.Model(&CNYWalletCharge{}).Where("wallet_id = ?", wallet.ID).Count(&count).Error)
			assert.EqualValues(t, 2, count)

			const payment = billingexpr.CNYAmount(123_000_000)
			require.Error(t, CreateCNYTopUp(db, 2, "invalid", "alipay", payment+1))
			require.NoError(t, CreateCNYTopUp(db, 2, "payment-a", "alipay", payment))
			require.Error(t, CreditCNYTopUp(db, "payment-a", "alipay", payment-1_000_000))
			require.ErrorIs(t, CreditCNYTopUp(db, "payment-a", "wxpay", payment), ErrPaymentMethodMismatch)
			require.ErrorIs(t, db.Where("user_id = ?", 2).Take(&CNYWallet{}).Error, gorm.ErrRecordNotFound)
			for range 2 {
				require.NoError(t, CreditCNYTopUp(db, "payment-a", "alipay", payment))
			}
			require.NoError(t, CreateCNYTopUp(db, 2, "payment-b", "alipay", payment))
			require.NoError(t, CreditCNYTopUp(db, "payment-b", "alipay", payment))
			var funded CNYWallet
			require.NoError(t, db.Where("user_id = ?", 2).Take(&funded).Error)
			assert.Equal(t, "2.46000000", funded.Balance.String())
			t.Run("legacy balance migrates only once", func(t *testing.T) {
				require.NoError(t, db.AutoMigrate(&User{}, &SubscriptionPlan{}, &UserSubscription{}))
				const points = 500_000
				legacy := User{Id: 3, Username: "migration-user", Quota: points}
				require.NoError(t, db.Create(&legacy).Error)
				preview, err := PreviewCNYWalletMigration(points)
				require.NoError(t, err)
				assert.Equal(t, "7.30000000", preview.String())
				require.Error(t, ApplyCNYWalletMigration(db, legacy.Id, points-1))
				for range 2 {
					require.NoError(t, ApplyCNYWalletMigration(db, legacy.Id, points))
				}
				var wallet CNYWallet
				require.NoError(t, db.Where("user_id = ?", legacy.Id).Take(&wallet).Error)
				assert.Equal(t, preview, wallet.Balance)
				require.NoError(t, db.First(&legacy, legacy.Id).Error)
				assert.Equal(t, points, legacy.Quota)

				users := []User{
					{Id: 4, Username: "batch-first", AffCode: "bat1", Quota: points},
					{Id: 5, Username: "batch-last", AffCode: "bat2", Quota: points},
				}
				require.NoError(t, db.Create(&users).Error)
				require.NoError(t, db.AutoMigrate(&Token{}))
				tokens := []Token{
					{Id: 11, UserId: users[0].Id, Key: "migration-limited-fixture", RemainQuota: points},
					{Id: 12, UserId: users[0].Id, Key: "migration-unlimited-fixture", UnlimitedQuota: true},
				}
				require.NoError(t, db.Create(&tokens).Error)
				legacyPlan := SubscriptionPlan{Title: "Legacy plan", QuotaResetPeriod: SubscriptionResetCustom, QuotaResetCustomSeconds: 7200}
				require.NoError(t, db.Create(&legacyPlan).Error)
				now := common.GetTimestamp()
				sub := UserSubscription{UserId: users[0].Id, PlanId: legacyPlan.Id, Status: "active",
					AmountTotal: 500_000, AmountUsed: 100_000, StartTime: now - 600, EndTime: now + 604800, LastResetTime: now - 300, NextResetTime: now + 6900}
				require.NoError(t, db.Create(&sub).Error)
				plan, err := BuildCNYWalletMigrationPlan(db)
				require.NoError(t, err)
				require.Len(t, plan.Accounts, 3)
				require.Len(t, plan.Tokens, 1)
				require.Len(t, plan.Subscriptions, 1)
				assert.Equal(t, "7.30000000", plan.Subscriptions[0].Budget)
				assert.Equal(t, "1.46000000", plan.Subscriptions[0].Spent)
				assert.Equal(t, sub.LastResetTime, plan.Subscriptions[0].WindowStart)
				assert.Equal(t, sub.EndTime, plan.Subscriptions[0].EndAt)
				assert.Equal(t, "21.90000000", plan.Total)
				assert.Equal(t, "7.30000000", plan.TokenTotal)
				require.NoError(t, db.Model(&users[1]).UpdateColumn("quota", points+1).Error)
				require.Error(t, ApplyCNYWalletMigrationPlan(db, plan))
				require.ErrorIs(t, db.Where("user_id = ?", users[0].Id).Take(&CNYWallet{}).Error, gorm.ErrRecordNotFound)

				plan, err = BuildCNYWalletMigrationPlan(db)
				require.NoError(t, err)
				for range 2 {
					require.NoError(t, ApplyCNYWalletMigrationPlan(db, plan))
				}
				assert.Equal(t, "21.90001460", plan.Total)
				wallet = CNYWallet{}
				require.NoError(t, db.Where("user_id = ?", users[1].Id).Take(&wallet).Error)
				assert.Equal(t, "7.30001460", wallet.Balance.String())
				token := CNYTokenFunding{ID: tokens[0].Id, Required: true}
				_, err = ReserveCNYBalance(db, users[0].Id, token, "migrated-token-charge", 10_000_000, "wallet_only")
				require.NoError(t, err)
				require.NoError(t, SettleCNYWallet(db, users[0].Id, "migrated-token-charge", 10_000_000))
				require.NoError(t, ApplyCNYWalletMigrationPlan(db, plan))
				var limit CNYTokenBudget
				require.NoError(t, db.Where("token_id = ?", tokens[0].Id).Take(&limit).Error)
				assert.Equal(t, "7.20000000", limit.Remaining.String())
				require.NoError(t, db.Take(&tokens[0], tokens[0].Id).Error)
				assert.Equal(t, points, tokens[0].RemainQuota)
				_, err = ReserveCNYBalance(db, users[0].Id, token, "migrated-subscription-charge", 584_000_000, "subscription_only")
				require.NoError(t, err)
				require.NoError(t, SettleCNYWallet(db, users[0].Id, "migrated-subscription-charge", 584_000_000))
				_, err = ReserveCNYBalance(db, users[0].Id, token, "over-migrated-subscription", 1, "subscription_only")
				require.ErrorIs(t, err, ErrInsufficientCNYBalance)
				require.NoError(t, ApplyCNYWalletMigrationPlan(db, plan))
				require.NoError(t, db.Take(&sub, sub.Id).Error)
				assert.Equal(t, int64(100_000), sub.AmountUsed)
			})
			t.Run("subscription funds before wallet", func(t *testing.T) {
				plan := CNYSubscriptionPlan{
					Title: "CNY plan", Price: 50_000_000, Budget: 30_000_000,
					DurationUnit: SubscriptionDurationDay, DurationValue: 1, Enabled: true, AllowWalletExcess: true,
				}
				require.NoError(t, db.Create(&plan).Error)
				for range 2 {
					require.NoError(t, PurchaseCNYSubscription(db, 2, plan.ID, "subscription-order"))
				}
				budget := CNYTokenBudget{UserID: 2, TokenID: 1, Remaining: 36_000_000}
				require.NoError(t, db.Create(&budget).Error)
				token := CNYTokenFunding{ID: budget.TokenID, Required: true}
				_, err := ReserveCNYBalance(db, 2, token, "blocked-by-limit", 37_000_000, "wallet_only")
				require.ErrorIs(t, err, ErrInsufficientCNYTokenBudget)
				source, err := ReserveCNYBalance(db, 2, token, "subscription-request", 20_000_000, "subscription_first")
				require.NoError(t, err)
				assert.Equal(t, "subscription", source)
				for range 2 {
					require.NoError(t, SettleCNYWallet(db, 2, "subscription-request", 35_000_000))
				}
				var window CNYSubscriptionWindow
				var charge CNYWalletCharge
				require.NoError(t, db.Where("request_id = ?", "subscription-request").Take(&charge).Error)
				require.NoError(t, db.Take(&window, charge.SubscriptionWindowID).Error)
				assert.Equal(t, "0.30000000", window.Spent.String())
				require.NoError(t, db.First(&funded, funded.ID).Error)
				assert.Equal(t, "1.91000000", funded.Balance.String())
				require.NoError(t, db.First(&budget, budget.ID).Error)
				assert.Equal(t, "0.01000000", budget.Remaining.String())

				plan.ID, plan.Price, plan.Budget = 0, 0, 3_000_000
				require.NoError(t, db.Create(&plan).Error)
				require.NoError(t, PurchaseCNYSubscription(db, 2, plan.ID, "image-subscription"))
				_, err = ReserveCNYBalance(db, 2, CNYTokenFunding{}, "image-request", 2_000_000, "subscription_first")
				require.NoError(t, err)
				require.NoError(t, ExtendCNYReservation(db, 2, "image-request", 5_000_000))
				require.NoError(t, SettleCNYWallet(db, 2, "image-request", 0))
				require.NoError(t, db.First(&funded, funded.ID).Error)
				assert.Equal(t, "1.91000000", funded.Balance.String())
			})
			t.Run("filtered CNY consumption total", func(t *testing.T) {
				previous := LOG_DB
				LOG_DB = db
				t.Cleanup(func() { LOG_DB = previous })
				initCol()
				t.Cleanup(func() {
					common.SetDatabaseTypes(common.DatabaseTypeSQLite, common.DatabaseTypeSQLite)
					initCol()
				})
				require.NoError(t, db.AutoMigrate(&Log{}))
				rows := []Log{
					{Username: "alice", ModelName: "chat", CreatedAt: 20, Type: LogTypeConsume, Other: `{"billing_currency":"CNY","billing_amount":"90071992.54740993"}`},
					{Username: "alice", ModelName: "chat", CreatedAt: 21, Type: LogTypeConsume, Other: `{"billing_currency": "CNY", "billing_amount": "0.00000008"}`},
					{Username: "alice", ModelName: "chat", CreatedAt: 22, Type: LogTypeConsume, Quota: 12},
					{Username: "alice", ModelName: "chat", CreatedAt: 30, Type: LogTypeConsume, Other: `{"billing_currency":"CNY","billing_amount":"1.00000000"}`},
					{Username: "bob", ModelName: "chat", CreatedAt: 21, Type: LogTypeConsume, Other: `{"billing_currency":"CNY","billing_amount":"1.00000000"}`},
					{Username: "alice", ModelName: "video", CreatedAt: 21, Type: LogTypeConsume, Other: `{"billing_currency":"CNY","billing_amount":"5.00000000"}`},
				}
				require.NoError(t, db.Create(&rows).Error)
				stat, err := SumUsedQuota(LogTypeConsume, 20, 22, "chat", "alice", "", 0, "")
				require.NoError(t, err)
				assert.Equal(t, "90071992.54741001", stat.CNYAmount)
				assert.Equal(t, 12, stat.Quota)
				empty, err := SumUsedQuota(LogTypeConsume, 1, 10, "chat", "alice", "", 0, "")
				require.NoError(t, err)
				assert.Empty(t, empty.CNYAmount)
			})
		})
	}
}
