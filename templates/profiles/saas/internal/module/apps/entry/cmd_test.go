package entry

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/service"
)

// run 执行 apps 的子命令 args，返回标准输出和错误。和 app 一样，ctx 带着翻译器（默认语言 zh-CN）、没有租户。
func (f *fixture) run(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx := mlang.WithTranslator(t.Context(), translator(t))
	cmd := Command(context.Background(), func(ctx context.Context) (context.Context, *service.AppService) {
		return iscope.WithMemoryRepositories(ctx), f.apps
	},
		func(ctx context.Context) (context.Context, *service.SubscriptionService) {
			return iscope.WithMemoryRepositories(ctx), f.svc
		})
	cmd.SilenceErrors, cmd.SilenceUsage = true, true
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(ctx)
	return out.String(), err
}

// app 执行打印一个应用的子命令，返回打印的应用。
func (f *fixture) app(t *testing.T, args ...string) service.AppOutput {
	t.Helper()
	out, err := f.run(t, args...)
	require.NoError(t, err, args)
	var a service.AppOutput
	require.NoError(t, json.Unmarshal([]byte(out), &a), out)
	return a
}

// TestCommand 检查建应用、改信息、加依赖、上架停售停用、列出、给租户开通。
func TestCommand(t *testing.T) {
	f := newFixture()

	got := f.app(t, "create", "coupon", "--name", "Coupon", "--summary", "s", "--detail", "d", "--icon", "c.png", "--sort", "5")
	assert.Equal(t, service.AppOutput{
		Code: "coupon", Name: "Coupon", Summary: "s", Detail: "d", Icon: "c.png", Sort: 5,
		ChargeType: biz.ChargeFree, Status: biz.StatusDraft, DependsOn: []string{}, CreatedAt: at, UpdatedAt: at,
	}, got)
	assert.Equal(t, biz.ChargePaid, f.app(t, "create", "export", "--name", "Export", "--paid").ChargeType)

	got = f.app(t, "update", "coupon", "--summary", "", "--paid")
	assert.Equal(t, "Coupon", got.Name, "flags not given are kept")
	assert.Equal(t, "d", got.Detail)
	assert.Empty(t, got.Summary, "a flag given as empty clears it")
	assert.Equal(t, biz.ChargePaid, got.ChargeType)
	assert.Equal(t, biz.ChargeFree, f.app(t, "update", "coupon", "--paid=false").ChargeType)
	got = f.app(t, "update", "coupon", "--name", "Coupons", "--detail", "more", "--icon", "d.png", "--sort", "0")
	assert.Equal(t, []any{"Coupons", "more", "d.png", 0}, []any{got.Name, got.Detail, got.Icon, got.Sort})

	assert.Equal(t, []string{"shop"}, f.app(t, "dependency", "add", "coupon", "shop").DependsOn)
	assert.Empty(t, f.app(t, "dependency", "remove", "coupon", "shop").DependsOn)

	assert.Equal(t, biz.StatusOnSale, f.app(t, "publish", "coupon").Status)
	assert.Equal(t, biz.StatusOffSale, f.app(t, "unpublish", "coupon").Status)
	assert.Equal(t, biz.StatusDisabled, f.app(t, "disable", "coupon").Status)

	out, err := f.run(t, "list")
	require.NoError(t, err)
	var list service.ListAppOutput
	require.NoError(t, json.Unmarshal([]byte(out), &list), out)
	assert.Len(t, list.Items, 5)

	out, err = f.run(t, "grant", "shop1", "report", "--expires-at", "2027-01-01T08:00:00+08:00")
	require.NoError(t, err)
	var granted service.InstalledAppOutput
	require.NoError(t, json.Unmarshal([]byte(out), &granted), out)
	require.NotNil(t, granted.ExpiresAt)
	assert.Equal(t, time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), *granted.ExpiresAt)
	out, err = f.run(t, "grant", "SHOP1", "report")
	require.NoError(t, err)
	assert.Contains(t, out, `"expires_at": null`)
}

// TestCommandErrors 检查翻译后的错误提示。
func TestCommandErrors(t *testing.T) {
	f := newFixture()
	f.app(t, "create", "draft_a", "--name", "A")
	f.app(t, "create", "draft_b", "--name", "B")
	f.app(t, "dependency", "add", "draft_b", "draft_a")

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"create", "shop", "--name", "Shop"}, "应用编码已经被用了"},
		{[]string{"publish", "none"}, "应用不存在"},
		{[]string{"unpublish", "draft_a"}, "应用还是草稿，先上架"},
		{[]string{"publish", "draft_b"}, "它依赖的应用还是草稿，先上架那个"},
		{[]string{"dependency", "add", "draft_a", "draft_b"}, "这样依赖会绕成一圈"},
		{[]string{"dependency", "add", "shop", "report"}, "只有草稿状态的应用能改依赖"},
		{[]string{"dependency", "remove", "shop", "report"}, "只有草稿状态的应用能改依赖"},
		{[]string{"grant", "SHOP9", "report"}, "租户不存在"},
		{[]string{"grant", "SHOP1", "marketing"}, "先给这家租户开通这些应用：Shop"},
		{[]string{"grant", "SHOP1", "draft_a"}, "应用还是草稿，先上架"},
		{[]string{"grant", "SHOP1", "report", "--expires-at", "2027-01-01"}, "--expires-at 格式不对，写成 RFC 3339，如 2027-01-01T00:00:00Z"},
		{[]string{"create", "Bad Code", "--name", "x"}, "应用编码只能用小写字母、数字和下划线"},
	} {
		_, err := f.run(t, tt.args...)
		assert.EqualError(t, err, tt.want, "%v", tt.args)
	}

	f.app(t, "unpublish", "report")
	_, err := f.run(t, "grant", "SHOP1", "report")
	assert.EqualError(t, err, "应用没上架")

	// 几个字段都不合法时用 "; " 连起来
	_, err = f.run(t, "create", "x")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "name")
	_, err = f.run(t, "update", "shop", "--sort", "-1", "--name", "")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "; ")

	f.repo.FailOn = "list"
	_, err = f.run(t, "list")
	require.Error(t, err, "other errors are returned as they are")
}
