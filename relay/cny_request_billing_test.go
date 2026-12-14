package relay

import (
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	relayconstant "github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// TestCNYTextRequestBilling 验证文本请求的人民币预扣、结算和旧额度隔离。
func TestCNYTextRequestBilling(t *testing.T) {
	var driver gorm.Dialector = sqlite.Open(":memory:")
	if dsn := os.Getenv("NEW_API_CNY_TEST_POSTGRES_DSN"); dsn != "" {
		driver = postgres.Open(dsn)
		previousMain, previousLog := common.MainDatabaseType(), common.LogDatabaseType()
		common.SetDatabaseTypes(common.DatabaseTypePostgreSQL, common.DatabaseTypePostgreSQL)
		t.Cleanup(func() { common.SetDatabaseTypes(previousMain, previousLog) })
	}
	db, err := gorm.Open(driver, &gorm.Config{})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1)
	oldDB, oldLogDB := model.DB, model.LOG_DB
	oldOpts := common.OptionMap
	oldLogEnabled := common.LogConsumeEnabled
	oldRedisEnabled := common.RedisEnabled
	model.DB, model.LOG_DB = db, db
	common.LogConsumeEnabled = true
	common.RedisEnabled = false
	common.OptionMap = map[string]string{
		cnyChatPricesOption:  `{"cny-model":"tier(\"base\", p * 2 + c * 8)"}`,
		cnyImagePricesOption: `{"cny-image":"tier(\"image\", fixed(0.001)) * image_count"}`,
	}
	t.Cleanup(func() {
		model.DB, model.LOG_DB = oldDB, oldLogDB
		common.OptionMap = oldOpts
		common.LogConsumeEnabled = oldLogEnabled
		common.RedisEnabled = oldRedisEnabled
		assert.NoError(t, pool.Close())
	})
	require.NoError(t, db.AutoMigrate(&model.User{}, &model.CNYWallet{}, &model.CNYWalletCharge{}, &model.CNYSubscription{}, &model.CNYSubscriptionWindow{}, &model.CNYTokenBudget{}, &model.Log{}))
	user := model.User{Id: 100, Username: "cny-test", AffCode: "ctst", Quota: 12345}
	require.NoError(t, db.Create(&user).Error)
	wallet := model.CNYWallet{UserID: user.Id, Balance: 1_000_000}
	require.NoError(t, db.Create(&wallet).Error)
	ctx, _ := gin.CreateTestContext(httptest.NewRecorder())
	ctx.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
	info := &relaycommon.RelayInfo{
		UserId: user.Id, OriginModelName: "cny-model", TokenId: 70, TokenGroup: "default",
		UsingGroup: "default", UserGroup: "default", RequestId: "cny-relay-test", StartTime: time.Now(),
		RelayMode:   relayconstant.RelayModeChatCompletions,
		Request:     &dto.GeneralOpenAIRequest{Messages: []dto.Message{{Role: "user", Content: "hello"}}},
		ChannelMeta: &relaycommon.ChannelMeta{ChannelId: 1},
	}
	info.SetEstimatePromptTokens(100)
	handled, apiErr := prepareCNYRequestBilling(ctx, info, 100)
	require.True(t, handled)
	require.NotNil(t, apiErr)
	assert.Nil(t, info.CNYBilling)
	limit := model.CNYTokenBudget{TokenID: info.TokenId, UserID: user.Id}
	require.NoError(t, db.Create(&limit).Error)
	handled, apiErr = prepareCNYRequestBilling(ctx, info, 0)
	require.True(t, handled)
	require.NotNil(t, apiErr)
	require.NoError(t, db.Model(&limit).UpdateColumn("remaining", 1_000_000).Error)
	handled, apiErr = prepareCNYRequestBilling(ctx, info, 100)
	require.True(t, handled)
	require.Nil(t, apiErr)
	require.NotNil(t, info.CNYBilling)
	assert.Nil(t, info.Billing)
	require.NoError(t, db.First(&wallet, wallet.ID).Error)
	assert.Equal(t, "0.00980000", wallet.Balance.String())
	service.PostTextConsumeQuota(ctx, info, &dto.Usage{PromptTokens: 100, CompletionTokens: 25, TotalTokens: 125}, nil)
	require.NoError(t, db.First(&wallet, wallet.ID).Error)
	assert.Equal(t, "0.00960000", wallet.Balance.String())
	require.NoError(t, db.First(&user, user.Id).Error)
	assert.Equal(t, 12345, user.Quota)
	var log model.Log
	require.NoError(t, db.Where("user_id = ?", user.Id).Take(&log).Error)
	assert.Zero(t, log.Quota)
	assert.Contains(t, log.Other, `"billing_amount":"0.00040000"`)

	info.RequestId = "cny-image-test"
	info.OriginModelName = "cny-image"
	info.RelayMode = relayconstant.RelayModeImagesGenerations
	info.Request = &dto.ImageRequest{N: common.GetPointer(uint(1))}
	info.CNYBilling = nil
	handled, apiErr = prepareCNYRequestBilling(ctx, info, 0)
	require.True(t, handled)
	require.Nil(t, apiErr)
	require.Nil(t, service.PrepareImageBillingForRequest(ctx, info, 3))
	require.NoError(t, db.First(&wallet, wallet.ID).Error)
	assert.Equal(t, "0.00660000", wallet.Balance.String())
	info.UpdateImageCount(2)
	service.PostTextConsumeQuota(ctx, info, &dto.Usage{}, nil)
	require.NoError(t, db.First(&wallet, wallet.ID).Error)
	assert.Equal(t, "0.00760000", wallet.Balance.String())
	require.NoError(t, db.First(&limit, limit.ID).Error)
	assert.Equal(t, wallet.Balance, limit.Remaining)
}
