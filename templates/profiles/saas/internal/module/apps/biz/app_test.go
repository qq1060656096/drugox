package biz_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz/biztest"
)

// clockAt 是东八区的一个带纳秒的时刻，wantNow 是业务规则该用的时间：换成 UTC、截到微秒。
var (
	clockAt = time.Date(2026, 12, 26, 11, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	wantNow = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)
)

// clock 是测试里能拨动的时钟。
type clock struct{ t time.Time }

// now 返回时钟现在停在的时刻。
func (c *clock) now() time.Time { return c.t }

// newAppUsecase 返回时钟停在 clockAt 的 AppUsecase。
func newAppUsecase(repo biz.AppRepo) *biz.AppUsecase {
	return biz.NewAppUsecase(repo, biz.WithClock(func() time.Time { return clockAt }))
}

// fieldErrors 要求 err 是 *mvalid.Error，返回出错的字段名和规则。
func fieldErrors(t *testing.T, err error) []string {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	var got []string
	for _, f := range ve.Fields {
		got = append(got, f.Field+":"+f.Rule)
	}
	return got
}

// TestCreateApp 检查新建应用：整理、默认值、校验，编码被占时不新建。
func TestCreateApp(t *testing.T) {
	ctx := context.Background()
	uc := newAppUsecase(biztest.NewAppRepo())

	got, err := uc.CreateApp(ctx, biz.CreateAppParams{Code: " shop_2 ", Name: " Shop ", Summary: " sells ", Sort: 3})
	require.NoError(t, err)
	assert.Equal(t, &biz.App{
		ID: 1, Code: "shop_2", Name: "Shop", Summary: "sells", Sort: 3, ChargeType: biz.ChargeFree,
		Status: biz.StatusDraft, CreatedAt: wantNow, UpdatedAt: wantNow,
	}, got, "a new app is a free draft, strings are trimmed")

	paid, err := uc.CreateApp(ctx, biz.CreateAppParams{Code: "report", Name: "Report", ChargeType: biz.ChargePaid})
	require.NoError(t, err)
	assert.Equal(t, biz.ChargePaid, paid.ChargeType)

	_, err = uc.CreateApp(ctx, biz.CreateAppParams{Code: "shop_2", Name: "Another"})
	require.ErrorIs(t, err, biz.ErrCodeTaken)

	for _, tt := range []struct {
		name string
		p    biz.CreateAppParams
		want []string
	}{
		{"empty", biz.CreateAppParams{Code: " ", Name: " "}, []string{"code:required", "name:required"}},
		{"upper case", biz.CreateAppParams{Code: "Shop", Name: "Shop"}, []string{"code:format"}},
		{"dash", biz.CreateAppParams{Code: "my-shop", Name: "Shop"}, []string{"code:format"}},
		{"too long", biz.CreateAppParams{Code: strings.Repeat("a", 65), Name: strings.Repeat("名", 65)}, []string{"code:max", "name:max"}},
		{"long texts", biz.CreateAppParams{
			Code: "a", Name: "a", Icon: strings.Repeat("a", 256), Summary: strings.Repeat("名", 129), Detail: strings.Repeat("名", 10001),
		}, []string{"icon:max", "summary:max", "detail:max"}},
		{"sort and charge type", biz.CreateAppParams{Code: "a", Name: "a", Sort: -1, ChargeType: 3}, []string{"sort:min", "charge_type:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.CreateApp(ctx, tt.p)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}

	apps, err := uc.ListApps(ctx)
	require.NoError(t, err)
	assert.Len(t, apps, 2, "rejected apps are not saved")
}

// TestUpdateApp 检查只改给了的项，并且不改调用方传进来的字符串。
func TestUpdateApp(t *testing.T) {
	ctx := context.Background()
	repo := biztest.NewAppRepo(biz.App{
		Code: "shop", Name: "Shop", Icon: "a.png", Summary: "s", Detail: "d", Sort: 1,
		ChargeType: biz.ChargeFree, Status: biz.StatusOnSale,
	})
	uc := newAppUsecase(repo)

	name, sort := "  New name  ", 0
	got, err := uc.UpdateApp(ctx, biz.UpdateAppParams{
		Code: "shop", Name: &name, Summary: new(""), Sort: &sort, ChargeType: new(biz.ChargePaid),
	})
	require.NoError(t, err)
	assert.Equal(t, &biz.App{
		ID: 1, Code: "shop", Name: "New name", Icon: "a.png", Summary: "", Detail: "d", Sort: 0,
		ChargeType: biz.ChargePaid, Status: biz.StatusOnSale, DependsOn: []string{}, UpdatedAt: wantNow,
	}, got, "only the given fields change")
	assert.Equal(t, "  New name  ", name, "the caller's string is not changed")

	for _, tt := range []struct {
		name string
		p    biz.UpdateAppParams
		want []string
	}{
		{"no code", biz.UpdateAppParams{}, []string{"code:required"}},
		{"blank name", biz.UpdateAppParams{Code: "shop", Name: new("  ")}, []string{"name:min"}},
		{"sort and charge type", biz.UpdateAppParams{Code: "shop", Sort: new(-1), ChargeType: new(int8(0))},
			[]string{"sort:min", "charge_type:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdateApp(ctx, tt.p)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}

	_, err = uc.UpdateApp(ctx, biz.UpdateAppParams{Code: "none"})
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestSetAppStatus 检查状态的流转：草稿只能上架，上架前依赖的应用不能还是草稿。
func TestSetAppStatus(t *testing.T) {
	ctx := context.Background()
	repo := biztest.NewAppRepo(
		biz.App{Code: "shop", Status: biz.StatusDraft},
		biz.App{Code: "marketing", Status: biz.StatusDraft},
	)
	repo.Depend("marketing", "shop")
	uc := newAppUsecase(repo)
	set := func(code string, status int8) (*biz.App, error) {
		return uc.SetAppStatus(ctx, biz.SetAppStatusParams{Code: code, Status: status})
	}

	for _, status := range []int8{biz.StatusOffSale, biz.StatusDisabled} {
		_, err := set("shop", status)
		require.ErrorIs(t, err, biz.ErrDraft)
	}
	_, err := set("marketing", biz.StatusOnSale)
	require.ErrorIs(t, err, biz.ErrDependencyDraft)

	got, err := set("shop", biz.StatusOnSale)
	require.NoError(t, err)
	assert.Equal(t, biz.StatusOnSale, got.Status)
	assert.Equal(t, wantNow, got.UpdatedAt)
	got, err = set("marketing", biz.StatusOnSale)
	require.NoError(t, err)
	assert.Equal(t, []string{"shop"}, got.DependsOn)

	for _, status := range []int8{biz.StatusOffSale, biz.StatusDisabled, biz.StatusDisabled, biz.StatusOnSale} {
		got, err = set("shop", status)
		require.NoError(t, err)
		assert.Equal(t, status, got.Status)
	}

	_, err = set("shop", biz.StatusDraft)
	assert.Equal(t, []string{"status:oneof"}, fieldErrors(t, err), "a published app never goes back to draft")
	_, err = set("none", biz.StatusOnSale)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestDependency 检查加依赖、去依赖：只有草稿能改，不能绕成一圈。
func TestDependency(t *testing.T) {
	ctx := context.Background()
	repo := biztest.NewAppRepo(
		biz.App{Code: "a", Status: biz.StatusDraft},
		biz.App{Code: "b", Status: biz.StatusDraft},
		biz.App{Code: "c", Status: biz.StatusDraft},
		biz.App{Code: "live", Status: biz.StatusOnSale},
	)
	uc := newAppUsecase(repo)
	add := func(code, dependsOn string) (*biz.App, error) {
		return uc.AddDependency(ctx, biz.DependencyParams{Code: code, DependsOn: dependsOn})
	}

	got, err := add("a", "live")
	require.NoError(t, err)
	assert.Equal(t, []string{"live"}, got.DependsOn)
	_, err = add("a", "b")
	require.NoError(t, err)
	got, err = add("a", "b")
	require.NoError(t, err, "adding it again changes nothing")
	assert.Equal(t, []string{"b", "live"}, got.DependsOn, "sorted by code")
	_, err = add("b", "c")
	require.NoError(t, err)

	_, err = add("a", "a")
	require.ErrorIs(t, err, biz.ErrDependencyCycle)
	_, err = add("b", "a")
	require.ErrorIs(t, err, biz.ErrDependencyCycle)
	_, err = add("c", "a")
	require.ErrorIs(t, err, biz.ErrDependencyCycle, "through b")
	_, err = add("live", "a")
	require.ErrorIs(t, err, biz.ErrNotDraft)
	_, err = add("a", "none")
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = add("none", "a")
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = add("", "")
	assert.Equal(t, []string{"code:required", "depends_on:required"}, fieldErrors(t, err))

	got, err = uc.RemoveDependency(ctx, biz.DependencyParams{Code: "a", DependsOn: "live"})
	require.NoError(t, err)
	assert.Equal(t, []string{"b"}, got.DependsOn)
	got, err = uc.RemoveDependency(ctx, biz.DependencyParams{Code: "a", DependsOn: "live"})
	require.NoError(t, err, "removing it again changes nothing")
	assert.Equal(t, []string{"b"}, got.DependsOn)
	_, err = uc.RemoveDependency(ctx, biz.DependencyParams{Code: "live", DependsOn: "a"})
	require.ErrorIs(t, err, biz.ErrNotDraft)
}

// TestAppStorageErrors 检查仓储的错误原样返回。
func TestAppStorageErrors(t *testing.T) {
	ctx := context.Background()
	for _, failOn := range []string{"find", "list", "dependencies", "add-dependency"} {
		t.Run(failOn, func(t *testing.T) {
			repo := biztest.NewAppRepo(biz.App{Code: "a", Status: biz.StatusDraft}, biz.App{Code: "b", Status: biz.StatusDraft})
			repo.FailOn = failOn
			_, err := newAppUsecase(repo).AddDependency(ctx, biz.DependencyParams{Code: "a", DependsOn: "b"})
			require.ErrorIs(t, err, biztest.ErrStorage)
		})
	}
}
