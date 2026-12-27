package service

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz/biztest"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)

// newService 返回用内存仓储的 RoleService，里面开始时只有系统角色（ID 1）。
func newService() (*RoleService, *biztest.Repo) {
	repo := biztest.NewRepo(biz.Role{Type: biz.TypeSystem, Code: biz.CodeAdmin, CreatedAt: at, UpdatedAt: at})
	return NewRoleService(biz.NewRoleUsecase(repo, biz.WithClock(func() time.Time { return at }))), repo
}

// TestRoleService 走一遍增删改查，检查输出的字段。
func TestRoleService(t *testing.T) {
	svc, repo := newService()
	ctx := iscope.WithMemoryRepositories(t.Context())

	created, err := svc.CreateRole(ctx, &CreateRoleInput{Code: "Clerk", Name: " 店员 "})
	require.NoError(t, err)
	assert.Equal(t, &RoleOutput{ID: 2, Type: biz.TypeCustom, Code: "clerk", Name: "店员", CreatedAt: at, UpdatedAt: at}, created)
	body, err := json.Marshal(created)
	require.NoError(t, err)
	assert.JSONEq(t, `{"role_id":2,"type":2,"code":"clerk","name":"店员","created_at":"2026-12-26T03:00:00Z","updated_at":"2026-12-26T03:00:00Z"}`,
		string(body))

	got, err := svc.GetRole(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	updated, err := svc.UpdateRole(ctx, &UpdateRoleInput{ID: created.ID, Code: "cashier", Name: "收银"})
	require.NoError(t, err)
	assert.Equal(t, &RoleOutput{ID: 2, Type: biz.TypeCustom, Code: "cashier", Name: "收银", CreatedAt: at, UpdatedAt: at}, updated)

	list, err := svc.ListRoles(ctx)
	require.NoError(t, err)
	require.Len(t, list.Items, 2)
	assert.Equal(t, RoleOutput{ID: 1, Type: biz.TypeSystem, Code: "admin", Name: "Administrator", CreatedAt: at, UpdatedAt: at}, list.Items[0])
	assert.Equal(t, *updated, list.Items[1])

	ok, err := svc.IsAdmin(ctx, 5)
	require.NoError(t, err)
	assert.False(t, ok)
	repo.Assign(5, 1)
	ok, err = svc.IsAdmin(ctx, 5)
	require.NoError(t, err)
	assert.True(t, ok)

	require.NoError(t, svc.DeleteRole(ctx, created.ID))
	_, err = svc.GetRole(ctx, created.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestEmptyList 检查一个角色都没有时 items 是空数组，不是 null。
func TestEmptyList(t *testing.T) {
	svc := NewRoleService(biz.NewRoleUsecase(biztest.NewRepo()))
	list, err := svc.ListRoles(iscope.WithMemoryRepositories(t.Context()))
	require.NoError(t, err)
	body, err := json.Marshal(list)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[]}`, string(body))
}

// TestErrors 检查各个方法把错误原样返回。
func TestErrors(t *testing.T) {
	svc, repo := newService()
	ctx := iscope.WithMemoryRepositories(t.Context())

	var invalid *mvalid.Error
	_, err := svc.CreateRole(ctx, &CreateRoleInput{})
	require.ErrorAs(t, err, &invalid)
	_, err = svc.UpdateRole(ctx, &UpdateRoleInput{ID: 1, Code: "x", Name: "X"})
	require.ErrorIs(t, err, biz.ErrNotEditable)
	require.ErrorIs(t, svc.DeleteRole(ctx, 9), biz.ErrNotFound)

	for op, call := range map[string]func() error{
		"list":  func() error { _, err := svc.ListRoles(ctx); return err },
		"find":  func() error { _, err := svc.GetRole(ctx, 1); return err },
		"save":  func() error { _, err := svc.CreateRole(ctx, &CreateRoleInput{Code: "x", Name: "X"}); return err },
		"admin": func() error { _, err := svc.IsAdmin(ctx, 1); return err },
	} {
		repo.FailOn = op
		assert.ErrorIs(t, call(), biztest.ErrStorage, op)
	}
}
