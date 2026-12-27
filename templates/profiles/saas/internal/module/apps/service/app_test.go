package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz/biztest"
)

// TestAppService 检查平台管应用的各个方法：输入转成参数交给 biz，输出是改完后的整个应用。
// 校验和状态的规则在 biz 的测试里。
func TestAppService(t *testing.T) {
	ctx := iscope.WithMemoryRepositories(t.Context())
	svc := NewAppService(biz.NewAppUsecase(biztest.NewAppRepo()))

	list, err := svc.ListApp(ctx)
	require.NoError(t, err)
	require.NotNil(t, list.Items, "items is an empty array, not null, when there are none")
	assert.Empty(t, list.Items)

	shop, err := svc.CreateApp(ctx, &CreateAppInput{Code: "shop", Name: " Shop ", Icon: "a.png", Summary: "s", Detail: "d", Sort: 2})
	require.NoError(t, err)
	assert.Equal(t, &AppOutput{
		Code: "shop", Name: "Shop", Icon: "a.png", Summary: "s", Detail: "d", Sort: 2,
		ChargeType: biz.ChargeFree, Status: biz.StatusDraft, DependsOn: []string{},
		CreatedAt: shop.CreatedAt, UpdatedAt: shop.UpdatedAt,
	}, shop)
	_, err = svc.CreateApp(ctx, &CreateAppInput{Code: "coupon", Name: "Coupon", ChargeType: biz.ChargePaid})
	require.NoError(t, err)

	updated, err := svc.UpdateApp(ctx, &UpdateAppInput{Code: "shop", Name: new("Store"), Sort: new(0)})
	require.NoError(t, err)
	assert.Equal(t, "Store", updated.Name)
	assert.Zero(t, updated.Sort)
	assert.Equal(t, "d", updated.Detail, "fields not given are kept")

	got, err := svc.AddDependency(ctx, &AddDependencyInput{Code: "coupon", DependsOn: "shop"})
	require.NoError(t, err)
	assert.Equal(t, []string{"shop"}, got.DependsOn)
	got, err = svc.RemoveDependency(ctx, &RemoveDependencyInput{Code: "coupon", DependsOn: "shop"})
	require.NoError(t, err)
	assert.Empty(t, got.DependsOn)
	require.NotNil(t, got.DependsOn)

	got, err = svc.SetAppStatus(ctx, &SetAppStatusInput{Code: "shop", Status: biz.StatusOnSale})
	require.NoError(t, err)
	assert.Equal(t, biz.StatusOnSale, got.Status)

	list, err = svc.ListApp(ctx)
	require.NoError(t, err)
	require.Len(t, list.Items, 2)
	assert.Equal(t, "shop", list.Items[0].Code)

	_, err = svc.CreateApp(ctx, &CreateAppInput{Code: "shop", Name: "Shop"})
	require.ErrorIs(t, err, biz.ErrCodeTaken)
	_, err = svc.CreateApp(ctx, &CreateAppInput{})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
}
