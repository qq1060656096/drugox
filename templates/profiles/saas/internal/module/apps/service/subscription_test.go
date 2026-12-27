package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz/biztest"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)

// newSubscriptionService 用内存实现组装 SubscriptionService，返回它和带着 1 号租户的 ctx。
// 应用有：shop（上架）、coupon（上架，依赖 shop）、report（上架，收费）。租户 SHOP1 是 1 号。
func newSubscriptionService(t *testing.T) (*SubscriptionService, context.Context) {
	t.Helper()
	repo := biztest.NewAppRepo(
		biz.App{Code: "shop", Name: "Shop", Icon: "s.png", Summary: "sells", Detail: "d", ChargeType: biz.ChargeFree, Status: biz.StatusOnSale},
		biz.App{Code: "coupon", Name: "Coupon", ChargeType: biz.ChargeFree, Status: biz.StatusOnSale},
		biz.App{Code: "report", Name: "Report", ChargeType: biz.ChargePaid, Status: biz.StatusOnSale},
	)
	repo.Depend("coupon", "shop")
	uc := biz.NewSubscriptionUsecase(repo, biztest.NewSubscriptionRepo(),
		biz.WithClock(func() time.Time { return at }))
	return NewSubscriptionService(uc, biztest.Tenants{"SHOP1": 1}), mtenant.WithID(iscope.WithMemoryRepositories(t.Context()), "1")
}

// assertJSON 检查 v 编码成的 JSON 和 want 一样：字段名、哪些项省略是对外的约定。
func assertJSON(t *testing.T, want string, v any) {
	t.Helper()
	got, err := json.Marshal(v)
	require.NoError(t, err)
	assert.JSONEq(t, want, string(got))
}

// TestStoreOutput 检查商店列表和详情的输出。
func TestStoreOutput(t *testing.T) {
	svc, ctx := newSubscriptionService(t)

	list, err := svc.ListStoreApps(ctx)
	require.NoError(t, err)
	require.Len(t, list.Items, 3)
	assertJSON(t, `{"code":"shop","name":"Shop","icon":"s.png","summary":"sells","charge_type":1,"installed":false}`, list.Items[0])

	got, err := svc.GetStoreApp(ctx, "coupon")
	require.NoError(t, err)
	assertJSON(t, `{"code":"coupon","name":"Coupon","icon":"","summary":"","charge_type":1,"installed":false,"detail":"",
		"depends_on":[{"code":"shop","name":"Shop","installed":false}]}`, got)

	_, err = svc.InstallApp(ctx, "shop")
	require.NoError(t, err)
	got, err = svc.GetStoreApp(ctx, "shop")
	require.NoError(t, err)
	assertJSON(t, `{"code":"shop","name":"Shop","icon":"s.png","summary":"sells","charge_type":1,"installed":true,"detail":"d"}`, got)

	_, err = svc.GetStoreApp(ctx, "none")
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestInstalledOutput 检查开通了的应用的输出，包括不能用时的原因。
func TestInstalledOutput(t *testing.T) {
	svc, ctx := newSubscriptionService(t)

	list, err := svc.ListInstalledApps(ctx)
	require.NoError(t, err)
	assertJSON(t, `{"items":[]}`, list)

	got, err := svc.InstallApp(ctx, "shop")
	require.NoError(t, err)
	assertJSON(t, `{"code":"shop","name":"Shop","icon":"s.png","charge_type":1,"app_status":2,"status":1,
		"expires_at":null,"created_at":"2026-12-26T03:00:00Z","available":true}`, got)
	_, err = svc.InstallApp(ctx, "coupon")
	require.NoError(t, err)

	got, err = svc.DisableApp(ctx, &DisableAppInput{Code: "shop", Confirmed: true})
	require.NoError(t, err)
	assert.False(t, got.Available)
	assert.Equal(t, ReasonDisabledByTenant, got.UnavailableReason)
	list, err = svc.ListInstalledApps(ctx)
	require.NoError(t, err)
	require.Len(t, list.Items, 2)
	assert.Equal(t, ReasonDependencyUnavailable, list.Items[1].UnavailableReason)

	got, err = svc.EnableApp(ctx, "shop")
	require.NoError(t, err)
	assert.True(t, got.Available)
	assert.Empty(t, got.UnavailableReason)
	require.NoError(t, svc.CheckApp(ctx, "coupon"))

	got, err = svc.GrantApp(iscope.WithMemoryRepositories(t.Context()), &GrantAppInput{TenantCode: "SHOP1", Code: "report", ExpiresAt: new(at)})
	require.NoError(t, err)
	assert.Equal(t, ReasonExpired, got.UnavailableReason)
	require.NotNil(t, got.ExpiresAt)
	assert.Equal(t, at, *got.ExpiresAt)
}

// TestUnavailableReason 检查平台停用的应用给出的原因。
func TestUnavailableReason(t *testing.T) {
	assert.Equal(t, ReasonDisabledByPlatform, unavailableReason(biz.ErrAppDisabled))
	assert.Equal(t, ReasonDependencyUnavailable,
		unavailableReason(&biz.DependencyError{App: &biz.App{Code: "shop"}, Err: biz.ErrAppDisabled}))
	assert.Empty(t, unavailableReason(nil))
}

// TestGrantTenant 检查平台开通按参数选择租户，不沿用调用者的租户。
func TestGrantTenant(t *testing.T) {
	svc, ctx := newSubscriptionService(t)
	other := mtenant.WithID(ctx, "2")
	_, err := svc.GrantApp(other, &GrantAppInput{TenantCode: "SHOP9", Code: "report"})
	require.ErrorIs(t, err, biz.ErrTenantNotFound)
	_, err = svc.GrantApp(other, &GrantAppInput{TenantCode: "shop1", Code: "report"})
	require.NoError(t, err)
	require.NoError(t, svc.CheckApp(ctx, "report"))
	require.ErrorIs(t, svc.CheckApp(other, "report"), biz.ErrNotInstalled)
}
