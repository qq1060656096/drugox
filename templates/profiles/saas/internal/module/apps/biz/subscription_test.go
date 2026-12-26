package biz_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz/biztest"
)

// fixture 是用内存实现组装的两个 usecase。应用有这些，按商店里的顺序：
//
//	shop       免费
//	marketing  免费，依赖 shop
//	coupon     免费，依赖 marketing
//	report     收费
//	legacy     免费，停售
//	broken     免费，停用
//	beta       免费，草稿
//
// 除了标明的都是上架。租户有 SHOP1（ID 1）、SHOP2（ID 2）。
type fixture struct {
	apps          *biz.AppUsecase
	uc            *biz.SubscriptionUsecase
	repo          *biztest.AppRepo
	subscriptions *biztest.SubscriptionRepo
	clock         *clock
}

// newFixture 创建 fixture，时钟停在 clockAt。
func newFixture() *fixture {
	app := func(code string, charge, status int8) biz.App {
		return biz.App{Code: code, Name: code, ChargeType: charge, Status: status}
	}
	f := &fixture{
		repo: biztest.NewAppRepo(
			app("shop", biz.ChargeFree, biz.StatusOnSale),
			app("marketing", biz.ChargeFree, biz.StatusOnSale),
			app("coupon", biz.ChargeFree, biz.StatusOnSale),
			app("report", biz.ChargePaid, biz.StatusOnSale),
			app("legacy", biz.ChargeFree, biz.StatusOffSale),
			app("broken", biz.ChargeFree, biz.StatusDisabled),
			app("beta", biz.ChargeFree, biz.StatusDraft),
		),
		subscriptions: biztest.NewSubscriptionRepo(),
		clock:         &clock{t: clockAt},
	}
	f.repo.Depend("marketing", "shop")
	f.repo.Depend("coupon", "marketing")
	f.apps = biz.NewAppUsecase(f.repo, biz.WithClock(f.clock.now))
	f.uc = biz.NewSubscriptionUsecase(f.repo, f.subscriptions, biztest.Tenants{"SHOP1": 1, "SHOP2": 2},
		biz.WithClock(f.clock.now))
	return f
}

// tenant 返回带着租户 id 的 ctx。
func tenant(id string) context.Context { return mtenant.WithID(context.Background(), id) }

// install 给 1 号租户依次安装 codes。
func (f *fixture) install(t *testing.T, codes ...string) {
	t.Helper()
	for _, code := range codes {
		_, err := f.uc.InstallApp(tenant("1"), code)
		require.NoError(t, err, code)
	}
}

// setStatus 由平台把应用 code 改成 status。
func (f *fixture) setStatus(t *testing.T, code string, status int8) {
	t.Helper()
	_, err := f.apps.SetAppStatus(context.Background(), biz.SetAppStatusParams{Code: code, Status: status})
	require.NoError(t, err)
}

// codes 返回各项的应用编码。
func codes(items []*biz.Listing) []string {
	got := []string{}
	for _, l := range items {
		got = append(got, l.App.Code)
	}
	return got
}

// dependencyError 要求 err 是 *biz.DependencyError，返回它说的是哪个应用。
func dependencyError(t *testing.T, err error) string {
	t.Helper()
	var de *biz.DependencyError
	require.ErrorAs(t, err, &de)
	return de.App.Code
}

// TestStore 检查商店里只有上架的应用；停售、停用的应用，开通过的租户在已开通的应用里还看得到。
func TestStore(t *testing.T) {
	f := newFixture()
	ctx := tenant("1")

	items, err := f.uc.ListStoreApps(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"shop", "marketing", "coupon", "report"}, codes(items))
	for _, code := range []string{"legacy", "broken", "beta", "none"} {
		_, err = f.uc.GetStoreApp(ctx, code)
		require.ErrorIs(t, err, biz.ErrNotFound, code)
	}

	f.install(t, "shop")
	got, err := f.uc.GetStoreApp(ctx, "marketing")
	require.NoError(t, err)
	assert.Nil(t, got.Subscription)
	require.Equal(t, []string{"shop"}, codes(got.DependsOn))
	assert.NotNil(t, got.DependsOn[0].Subscription, "the dependency is installed")

	for _, status := range []int8{biz.StatusOffSale, biz.StatusDisabled} {
		f.setStatus(t, "shop", status)
		items, err = f.uc.ListStoreApps(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"marketing", "coupon", "report"}, codes(items), "only apps on sale are in the store")
		_, err = f.uc.GetStoreApp(ctx, "shop")
		require.ErrorIs(t, err, biz.ErrNotFound)
		items, err = f.uc.ListInstalledApps(ctx)
		require.NoError(t, err)
		assert.Equal(t, []string{"shop"}, codes(items), "the tenant that has it still sees it")
		_, err = f.uc.InstallApp(ctx, "shop")
		require.ErrorIs(t, err, biz.ErrInstalled)
		_, err = f.uc.InstallApp(tenant("2"), "shop")
		require.ErrorIs(t, err, biz.ErrNotFound)
	}
}

// TestInstall 检查自己安装：只能装免费的、看得到的，依赖的应用要先装。
func TestInstall(t *testing.T) {
	f := newFixture()
	ctx := tenant("1")

	_, err := f.uc.InstallApp(ctx, "coupon")
	var missing *biz.MissingDependenciesError
	require.ErrorAs(t, err, &missing)
	assert.Equal(t, "apps: required apps are not installed: marketing", missing.Error(), "direct dependencies only")

	got, err := f.uc.InstallApp(ctx, "shop")
	require.NoError(t, err)
	require.NotNil(t, got.Subscription)
	assert.Equal(t, &biz.Subscription{
		ID: 1, AppID: 1, Status: biz.SubscriptionEnabled, CreatedAt: wantNow, UpdatedAt: wantNow,
	}, got.Subscription)
	assert.NoError(t, got.Unavailable)

	_, err = f.uc.InstallApp(ctx, "shop")
	require.ErrorIs(t, err, biz.ErrInstalled)
	_, err = f.uc.InstallApp(ctx, "report")
	require.ErrorIs(t, err, biz.ErrPaid)
	for _, code := range []string{"legacy", "broken", "beta", "none"} {
		_, err = f.uc.InstallApp(ctx, code)
		require.ErrorIs(t, err, biz.ErrNotFound, code)
	}

	// 依赖的应用只看开没开通：禁用着也能装，装上了不能用
	_, err = f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "shop"})
	require.NoError(t, err)
	got, err = f.uc.InstallApp(ctx, "marketing")
	require.NoError(t, err)
	assert.Equal(t, "shop", dependencyError(t, got.Unavailable))

	items, err := f.uc.ListInstalledApps(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{"shop", "marketing"}, codes(items), "in the order they were installed")
	items, err = f.uc.ListInstalledApps(tenant("2"))
	require.NoError(t, err)
	assert.Empty(t, items, "the other tenant has nothing")
}

// TestDisableAndEnable 检查租户自己停用、启用：有启用着的应用依赖它时要确认，停用不改依赖它的应用。
func TestDisableAndEnable(t *testing.T) {
	f := newFixture()
	ctx := tenant("1")
	f.install(t, "shop", "marketing", "coupon")
	require.NoError(t, f.uc.CheckApp(ctx, "coupon"))

	_, err := f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "shop"})
	var dependents *biz.DependentsError
	require.ErrorAs(t, err, &dependents)
	assert.Equal(t, "apps: enabled apps depend on it: marketing, coupon", dependents.Error(), "indirect ones too")
	require.NoError(t, f.uc.CheckApp(ctx, "shop"), "nothing changed")

	f.clock.t = clockAt.Add(time.Hour)
	got, err := f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "shop", Confirmed: true})
	require.NoError(t, err)
	assert.Equal(t, biz.SubscriptionDisabled, got.Subscription.Status)
	assert.Equal(t, wantNow.Add(time.Hour), got.Subscription.UpdatedAt)
	assert.ErrorIs(t, got.Unavailable, biz.ErrSubscriptionDisabled)
	require.ErrorIs(t, f.uc.CheckApp(ctx, "shop"), biz.ErrSubscriptionDisabled)
	for _, code := range []string{"marketing", "coupon"} {
		err = f.uc.CheckApp(ctx, code)
		assert.Equal(t, "shop", dependencyError(t, err), "%s: the innermost app is named", code)
		assert.ErrorIs(t, err, biz.ErrSubscriptionDisabled, code)
	}

	got, err = f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "shop"})
	require.NoError(t, err, "disabling a disabled app needs no confirmation")
	assert.Equal(t, wantNow.Add(time.Hour), got.Subscription.UpdatedAt)

	got, err = f.uc.EnableApp(ctx, "shop")
	require.NoError(t, err)
	assert.Equal(t, biz.SubscriptionEnabled, got.Subscription.Status)
	require.NoError(t, f.uc.CheckApp(ctx, "coupon"), "the dependents work again")

	// 中间一层停用着时，它后面的本来就不能用，不用再提
	_, err = f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "marketing", Confirmed: true})
	require.NoError(t, err)
	_, err = f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "shop"})
	require.NoError(t, err)

	_, err = f.uc.EnableApp(ctx, "report")
	require.ErrorIs(t, err, biz.ErrNotInstalled)
	_, err = f.uc.DisableApp(ctx, biz.DisableAppParams{Code: "report"})
	require.ErrorIs(t, err, biz.ErrNotInstalled)
	_, err = f.uc.EnableApp(ctx, "beta")
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = f.uc.DisableApp(ctx, biz.DisableAppParams{})
	assert.Equal(t, []string{"code:required"}, fieldErrors(t, err))
	_, err = f.uc.EnableApp(tenant("2"), "shop")
	require.ErrorIs(t, err, biz.ErrNotInstalled, "the other tenant cannot change it")
}

// TestCheckApp 检查能不能用：没开通、平台停用、到期都不行，依赖的应用不能用时也不行。
func TestCheckApp(t *testing.T) {
	f := newFixture()
	ctx := tenant("1")
	require.ErrorIs(t, f.uc.CheckApp(ctx, "shop"), biz.ErrNotInstalled)
	require.ErrorIs(t, f.uc.CheckApp(ctx, "none"), biz.ErrNotInstalled)

	f.install(t, "shop", "marketing")
	f.setStatus(t, "shop", biz.StatusOffSale)
	require.NoError(t, f.uc.CheckApp(ctx, "shop"), "stopping the sale does not affect tenants that have it")
	require.ErrorIs(t, f.uc.CheckApp(tenant("2"), "shop"), biz.ErrNotInstalled)

	f.setStatus(t, "shop", biz.StatusDisabled)
	require.ErrorIs(t, f.uc.CheckApp(ctx, "shop"), biz.ErrAppDisabled)
	err := f.uc.CheckApp(ctx, "marketing")
	assert.Equal(t, "shop", dependencyError(t, err))
	assert.ErrorIs(t, err, biz.ErrAppDisabled)
	assert.EqualError(t, err, "apps: required app shop is unavailable: apps: disabled by the platform")

	// 库里万一有环（加依赖时拦住了的），也能查完
	f.setStatus(t, "shop", biz.StatusOnSale)
	f.repo.Depend("shop", "marketing")
	require.NoError(t, f.uc.CheckApp(ctx, "marketing"))
}

// TestGrant 检查平台给租户开通：收费的也能开通，开通过的只改到期时间。
func TestGrant(t *testing.T) {
	f := newFixture()
	// ctx 里是 2 号租户：GrantApp 只认参数里的租户
	grant := func(code string, expiresAt *time.Time) (*biz.Listing, error) {
		return f.uc.GrantApp(tenant("2"), biz.GrantAppParams{TenantCode: "shop1", Code: code, ExpiresAt: expiresAt})
	}
	expiresAt := clockAt.Add(24 * time.Hour)

	got, err := grant("report", &expiresAt)
	require.NoError(t, err)
	require.NotNil(t, got.Subscription.ExpiresAt)
	assert.Equal(t, wantNow.Add(24*time.Hour), *got.Subscription.ExpiresAt, "UTC with microseconds")
	require.NoError(t, f.uc.CheckApp(tenant("1"), "report"))
	require.ErrorIs(t, f.uc.CheckApp(tenant("2"), "report"), biz.ErrNotInstalled)

	f.clock.t = expiresAt.Truncate(time.Microsecond)
	require.ErrorIs(t, f.uc.CheckApp(tenant("1"), "report"), biz.ErrExpired, "expired at that very moment")
	_, err = grant("report", nil)
	require.NoError(t, err)
	require.NoError(t, f.uc.CheckApp(tenant("1"), "report"), "no expiry")

	// 开通过的：停售了也能改到期时间，租户的停用不动
	_, err = f.uc.DisableApp(tenant("1"), biz.DisableAppParams{Code: "report"})
	require.NoError(t, err)
	f.setStatus(t, "report", biz.StatusOffSale)
	got, err = grant("report", new(f.clock.t.Add(time.Hour)))
	require.NoError(t, err)
	assert.Equal(t, biz.SubscriptionDisabled, got.Subscription.Status)

	_, err = grant("legacy", nil)
	require.ErrorIs(t, err, biz.ErrNotOnSale)
	_, err = grant("broken", nil)
	require.ErrorIs(t, err, biz.ErrNotOnSale)
	_, err = grant("beta", nil)
	require.ErrorIs(t, err, biz.ErrDraft)
	_, err = grant("none", nil)
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = grant("marketing", nil)
	var missing *biz.MissingDependenciesError
	require.ErrorAs(t, err, &missing)

	_, err = f.uc.GrantApp(context.Background(), biz.GrantAppParams{TenantCode: "SHOP9", Code: "report"})
	require.ErrorIs(t, err, biz.ErrTenantNotFound)
	_, err = f.uc.GrantApp(context.Background(), biz.GrantAppParams{})
	assert.Equal(t, []string{"tenant_code:required", "code:required"}, fieldErrors(t, err))
}

// TestSubscriptionStorageErrors 检查仓储的错误原样返回，ctx 里没有租户时也是。
func TestSubscriptionStorageErrors(t *testing.T) {
	for _, failOn := range []string{"list", "save"} {
		t.Run(failOn, func(t *testing.T) {
			f := newFixture()
			f.subscriptions.FailOn = failOn
			_, err := f.uc.InstallApp(tenant("1"), "shop")
			require.ErrorIs(t, err, biztest.ErrStorage)
		})
	}
	t.Run("update", func(t *testing.T) {
		f := newFixture()
		f.install(t, "shop")
		f.subscriptions.FailOn = "update"
		_, err := f.uc.DisableApp(tenant("1"), biz.DisableAppParams{Code: "shop"})
		require.ErrorIs(t, err, biztest.ErrStorage)
		_, err = f.uc.GrantApp(context.Background(), biz.GrantAppParams{TenantCode: "SHOP1", Code: "shop"})
		require.ErrorIs(t, err, biztest.ErrStorage)
	})
	t.Run("no tenant", func(t *testing.T) {
		require.ErrorIs(t, newFixture().uc.CheckApp(context.Background(), "shop"), biztest.ErrNoTenant)
	})
}
