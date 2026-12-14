package model

import (
	"errors"
	"fmt"
	"math"
	"os"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/billingexpr"
	"github.com/shopspring/decimal"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// legacyCNYMinorUnitsPerQuota 固定一次性迁移口径：50 万旧额度折合人民币 7.30 元。
const legacyCNYMinorUnitsPerQuota int64 = 1460

// CNYWalletMigration 记录每个用户已导入的旧余额，防止切换重试重复入账。
type CNYWalletMigration struct {
	ID          int
	UserID      int                   `gorm:"not null;uniqueIndex;comment:原账户编号"`
	LegacyQuota int64                 `gorm:"not null;comment:切换前旧余额"`
	Amount      billingexpr.CNYAmount `gorm:"not null;comment:迁入人民币金额单位为一亿分之一元"`
	CreatedAt   int64                 `gorm:"comment:迁移时间戳"`
}

// CNYWalletMigrationPlan 保存可复核的逐户余额快照和人民币汇总。
type CNYWalletMigrationPlan struct {
	Accounts      []CNYWalletMigrationAccount     `json:"accounts"`
	Total         string                          `json:"total_cny"`
	Tokens        []CNYTokenMigrationEntry        `json:"tokens"`
	TokenTotal    string                          `json:"token_total_cny,omitempty"`
	Subscriptions []CNYSubscriptionMigrationEntry `json:"subscriptions"`
}

// CNYWalletMigrationAccount 保存单一账户的迁移输入、预览金额和阻止原因。
type CNYWalletMigrationAccount struct {
	UserID      int    `json:"user_id"`
	LegacyQuota int64  `json:"legacy_quota"`
	Amount      string `json:"amount_cny,omitempty"`
	Blocked     string `json:"blocked,omitempty"`
}

// CNYTokenMigrationEntry 保存有限额令牌的迁移快照，不包含令牌密钥。
type CNYTokenMigrationEntry struct {
	TokenID     int    `json:"token_id"`
	UserID      int    `json:"user_id"`
	LegacyQuota int64  `json:"legacy_quota"`
	Amount      string `json:"amount_cny,omitempty"`
	Blocked     string `json:"blocked,omitempty"`
}

// legacyLimitedTokens 筛选仍属于有效账户且需要保留余额上限的旧令牌。
func legacyLimitedTokens(db *gorm.DB) *gorm.DB {
	return db.Model(&Token{}).
		Where("unlimited_quota = ?", false).
		Where("user_id IN (?)", db.Session(&gorm.Session{NewDB: true}).Model(&User{}).Select("id"))
}

// OpenCNYWalletMigrationDB 供离线迁移命令打开显式指定的主库，不执行启动迁移。
func OpenCNYWalletMigrationDB() (*gorm.DB, error) {
	const envName = "CNY_MIGRATION_SQL_DSN"
	if os.Getenv(envName) == "" {
		return nil, fmt.Errorf("%s is required", envName)
	}
	db, dialect, err := chooseDB(envName, false)
	if err != nil {
		return nil, fmt.Errorf("could not open migration database")
	}
	common.SetMainDatabaseType(dialect)
	return db, nil
}

// BuildCNYWalletMigrationPlan 读取有效账户并生成批量预览，不修改任何余额。
func BuildCNYWalletMigrationPlan(db *gorm.DB) (CNYWalletMigrationPlan, error) {
	plan := CNYWalletMigrationPlan{Accounts: []CNYWalletMigrationAccount{}, Tokens: []CNYTokenMigrationEntry{}}
	total := decimal.Zero
	var users []User
	result := db.Select("id", "quota").Order("id").FindInBatches(&users, 500, func(_ *gorm.DB, _ int) error {
		for _, user := range users {
			entry := CNYWalletMigrationAccount{UserID: user.Id, LegacyQuota: int64(user.Quota)}
			amount, err := PreviewCNYWalletMigration(entry.LegacyQuota)
			if err != nil {
				entry.Blocked = err.Error()
			} else {
				entry.Amount = amount.String()
				total = total.Add(decimal.NewFromInt(int64(amount)))
			}
			plan.Accounts = append(plan.Accounts, entry)
		}
		return nil
	})
	plan.Total = total.Shift(-8).StringFixed(8)
	if result.Error != nil {
		return plan, result.Error
	}
	tokenTotal := decimal.Zero
	var tokens []Token
	result = legacyLimitedTokens(db).Select("id", "user_id", "remain_quota").Order("id").FindInBatches(&tokens, 500, func(_ *gorm.DB, _ int) error {
		for _, token := range tokens {
			entry := CNYTokenMigrationEntry{TokenID: token.Id, UserID: token.UserId, LegacyQuota: int64(token.RemainQuota)}
			amount, err := PreviewCNYWalletMigration(entry.LegacyQuota)
			if err != nil {
				entry.Blocked = err.Error()
			} else {
				entry.Amount = amount.String()
				tokenTotal = tokenTotal.Add(decimal.NewFromInt(int64(amount)))
			}
			plan.Tokens = append(plan.Tokens, entry)
		}
		return nil
	})
	plan.TokenTotal = tokenTotal.Shift(-8).StringFixed(8)
	if result.Error != nil {
		return plan, result.Error
	}
	var err error
	plan.Subscriptions, err = buildCNYSubscriptionMigrations(db, time.Now())
	return plan, err
}

// ApplyCNYWalletMigrationPlan 在同一事务中核对并导入整份计划，旧余额变化则全部回滚。
func ApplyCNYWalletMigrationPlan(db *gorm.DB, plan CNYWalletMigrationPlan) error {
	total := decimal.Zero
	accountIDs := make(map[int]bool, len(plan.Accounts))
	previousID := 0
	for _, account := range plan.Accounts {
		amount, err := PreviewCNYWalletMigration(account.LegacyQuota)
		if err != nil || account.Blocked != "" || account.UserID <= previousID || account.Amount != amount.String() {
			return fmt.Errorf("invalid or blocked migration account %d", account.UserID)
		}
		previousID = account.UserID
		accountIDs[account.UserID] = true
		total = total.Add(decimal.NewFromInt(int64(amount)))
	}
	if plan.Total != total.Shift(-8).StringFixed(8) {
		return fmt.Errorf("CNY migration total does not match account amounts")
	}
	if plan.Tokens != nil {
		tokenTotal := decimal.Zero
		previousID := 0
		for _, token := range plan.Tokens {
			amount, err := PreviewCNYWalletMigration(token.LegacyQuota)
			if err != nil || token.Blocked != "" || token.TokenID <= previousID || !accountIDs[token.UserID] || token.Amount != amount.String() {
				return fmt.Errorf("invalid or blocked migration token %d", token.TokenID)
			}
			previousID = token.TokenID
			tokenTotal = tokenTotal.Add(decimal.NewFromInt(int64(amount)))
		}
		if plan.TokenTotal != tokenTotal.Shift(-8).StringFixed(8) {
			return fmt.Errorf("CNY migration total does not match token limits")
		}
	}

	return db.Transaction(func(tx *gorm.DB) error {
		var count int64
		if err := tx.Model(&User{}).Count(&count).Error; err != nil {
			return err
		}
		if count != int64(len(plan.Accounts)) {
			return fmt.Errorf("account count changed after migration preview")
		}
		for _, account := range plan.Accounts {
			if err := applyCNYWalletMigration(tx, account.UserID, account.LegacyQuota); err != nil {
				return fmt.Errorf("migrating wallet %d: %w", account.UserID, err)
			}
		}
		if plan.Tokens != nil {
			if err := legacyLimitedTokens(tx).Count(&count).Error; err != nil {
				return err
			}
			if count != int64(len(plan.Tokens)) {
				return fmt.Errorf("limited token count changed after migration preview")
			}
			for _, token := range plan.Tokens {
				if err := applyCNYTokenMigration(tx, token); err != nil {
					return fmt.Errorf("migrating token %d: %w", token.TokenID, err)
				}
			}
		}
		if plan.Subscriptions != nil {
			return applyCNYSubscriptionMigrations(tx, plan.Subscriptions, accountIDs, time.Now())
		}
		return nil
	})
}

// applyCNYTokenMigration 核对旧令牌余额，并只创建一次对应的人民币限额。
func applyCNYTokenMigration(tx *gorm.DB, entry CNYTokenMigrationEntry) error {
	var token Token
	if err := lockForUpdate(tx).Select("id", "user_id", "remain_quota", "unlimited_quota").Take(&token, entry.TokenID).Error; err != nil {
		return err
	}
	if token.UnlimitedQuota || token.UserId != entry.UserID || int64(token.RemainQuota) != entry.LegacyQuota {
		return fmt.Errorf("legacy token changed after migration preview")
	}
	var existing CNYTokenBudget
	err := tx.Where("token_id = ?", token.Id).Take(&existing).Error
	if err == nil {
		if existing.UserID == entry.UserID && existing.MigratedLegacyQuota != nil && *existing.MigratedLegacyQuota == entry.LegacyQuota {
			return nil
		}
		return fmt.Errorf("CNY token budget already configured")
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	amount, err := PreviewCNYWalletMigration(entry.LegacyQuota)
	if err != nil {
		return err
	}
	return tx.Create(&CNYTokenBudget{
		TokenID: token.Id, UserID: token.UserId, Remaining: amount, MigratedLegacyQuota: &entry.LegacyQuota,
	}).Error
}

// PreviewCNYWalletMigration 按确认的切换口径计算应转余额，不写入数据。
func PreviewCNYWalletMigration(quota int64) (billingexpr.CNYAmount, error) {
	if quota < 0 || quota > math.MaxInt64/legacyCNYMinorUnitsPerQuota {
		return 0, fmt.Errorf("legacy wallet balance is outside the CNY migration range")
	}
	return billingexpr.CNYAmount(quota * legacyCNYMinorUnitsPerQuota), nil
}

// ApplyCNYWalletMigration 导入一个已核对的余额快照，旧额度和历史账单保留原值。
func ApplyCNYWalletMigration(db *gorm.DB, userID int, expectedQuota int64) error {
	return db.Transaction(func(tx *gorm.DB) error {
		return applyCNYWalletMigration(tx, userID, expectedQuota)
	})
}

// applyCNYWalletMigration 使用调用方事务核对旧额度并写入新账本。
func applyCNYWalletMigration(tx *gorm.DB, userID int, expectedQuota int64) error {
	if userID <= 0 {
		return fmt.Errorf("invalid CNY migration user")
	}
	amount, err := PreviewCNYWalletMigration(expectedQuota)
	if err != nil {
		return err
	}
	var user User
	if err := lockForUpdate(tx).Select("id", "quota").Take(&user, userID).Error; err != nil {
		return err
	}
	if int64(user.Quota) != expectedQuota {
		return fmt.Errorf("legacy wallet balance changed after migration preview")
	}
	var migration CNYWalletMigration
	err = tx.Where("user_id = ?", userID).Take(&migration).Error
	if err == nil {
		if migration.LegacyQuota != expectedQuota {
			return fmt.Errorf("CNY wallet was migrated with a different balance")
		}
		return nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return err
	}
	wallet := CNYWallet{UserID: userID}
	if err := tx.Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "user_id"}}, DoNothing: true,
	}).Create(&wallet).Error; err != nil {
		return err
	}
	if amount != 0 {
		update := tx.Model(&CNYWallet{}).
			Where("user_id = ? AND balance >= 0 AND balance <= ?", userID, math.MaxInt64-int64(amount)).
			UpdateColumn("balance", gorm.Expr("balance + ?", amount))
		if update.Error != nil {
			return update.Error
		}
		if update.RowsAffected != 1 {
			return fmt.Errorf("CNY wallet balance exceeds migration limit")
		}
	}
	return tx.Create(&CNYWalletMigration{UserID: userID, LegacyQuota: expectedQuota, Amount: amount}).Error
}
