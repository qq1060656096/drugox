package biz_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz/biztest"
)

// clockAt 是东八区的一个带纳秒的时刻，wantNow 是业务规则该用的时间：换成 UTC、截到微秒。
var (
	clockAt = time.Date(2026, 12, 26, 11, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	wantNow = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)
)

// 内存仓储里开始时的三个角色的 ID：系统角色、自定义角色、应用角色。
const (
	adminID  uint64 = 1
	clerkID  uint64 = 2
	appRole  uint64 = 3
	noSuchID uint64 = 9
)

// newUsecase 返回时钟停在 clockAt 的 RoleUsecase，和它用的内存仓储。
func newUsecase() (*biz.RoleUsecase, *biztest.Repo) {
	repo := biztest.NewRepo(
		biz.Role{Type: biz.TypeSystem, Code: biz.CodeAdmin},
		biz.Role{Type: biz.TypeCustom, Code: "clerk", Name: "店员"},
		biz.Role{Type: biz.TypeApp, Code: "shop.cashier"},
	)
	return biz.NewRoleUsecase(repo, biz.WithClock(func() time.Time { return clockAt })), repo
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

// invalid 是新建和修改共用的校验用例。
var invalid = []struct {
	name       string
	code, role string
	want       []string
}{
	{name: "all empty", code: " ", role: " ", want: []string{"code:required", "name:required"}},
	{name: "too long", code: strings.Repeat("a", 65), role: strings.Repeat("名", 65), want: []string{"code:max", "name:max"}},
	{name: "dot", code: "shop.cashier", role: "Clerk", want: []string{"code:format"}},
	{name: "space inside", code: "shop clerk", role: "Clerk", want: []string{"code:format"}},
	{name: "not ascii", code: "店员", role: "Clerk", want: []string{"code:format"}},
	{name: "reserved", code: "admin", role: "Clerk", want: []string{"code:reserved"}},
	{name: "reserved in another case", code: " ADMIN ", role: "Clerk", want: []string{"code:reserved"}},
}

// TestNewRole 检查工厂整理编码和名字，新角色是自定义角色。
func TestNewRole(t *testing.T) {
	r, err := biz.NewRole(t.Context(), biz.CreateRoleParams{Code: " Sales_01-a ", Name: " 销售 "}, wantNow)
	require.NoError(t, err)
	assert.Equal(t, &biz.Role{Type: biz.TypeCustom, Code: "sales_01-a", Name: "销售", CreatedAt: wantNow, UpdatedAt: wantNow}, r)

	longest, err := biz.NewRole(t.Context(), biz.CreateRoleParams{Code: strings.Repeat("a", 64), Name: strings.Repeat("名", 64)}, wantNow)
	require.NoError(t, err, "64 characters are allowed")
	assert.Len(t, longest.Code, 64)

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := biz.NewRole(t.Context(), biz.CreateRoleParams{Code: tt.code, Name: tt.role}, wantNow)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}
}

// TestCreateRole 检查新建：时间由时钟给，编码被占时返回 ErrCodeTaken，参数不对时不存。
func TestCreateRole(t *testing.T) {
	uc, _ := newUsecase()
	r, err := uc.CreateRole(t.Context(), biz.CreateRoleParams{Code: "Sales", Name: "销售"})
	require.NoError(t, err)
	assert.Equal(t, &biz.Role{ID: 4, Type: biz.TypeCustom, Code: "sales", Name: "销售", CreatedAt: wantNow, UpdatedAt: wantNow}, r)

	_, err = uc.CreateRole(t.Context(), biz.CreateRoleParams{Code: "CLERK", Name: "Other"})
	require.ErrorIs(t, err, biz.ErrCodeTaken)
	_, err = uc.CreateRole(t.Context(), biz.CreateRoleParams{Code: "admin", Name: "Other"})
	assert.Equal(t, []string{"code:reserved"}, fieldErrors(t, err))
	roles, err := uc.ListRoles(t.Context())
	require.NoError(t, err)
	assert.Len(t, roles, 4)
}

// TestUpdateRole 检查修改：整体替换编码和名字，只有自定义角色能改。
func TestUpdateRole(t *testing.T) {
	uc, repo := newUsecase()
	r, err := uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: clerkID, Code: " Cashier ", Name: " 收银 "})
	require.NoError(t, err)
	assert.Equal(t, &biz.Role{ID: clerkID, Type: biz.TypeCustom, Code: "cashier", Name: "收银", UpdatedAt: wantNow}, r)

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: clerkID, Code: tt.code, Name: tt.role})
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}

	_, err = uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: noSuchID, Code: "x", Name: "X"})
	require.ErrorIs(t, err, biz.ErrNotFound)
	for _, id := range []uint64{adminID, appRole} {
		_, err = uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: id, Code: "x", Name: "X"})
		require.ErrorIs(t, err, biz.ErrNotEditable, "role %d", id)
		// 不能改的角色不看参数
		_, err = uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: id, Code: biz.CodeAdmin})
		require.ErrorIs(t, err, biz.ErrNotEditable, "role %d", id)
	}

	_, err = uc.CreateRole(t.Context(), biz.CreateRoleParams{Code: "sales", Name: "销售"})
	require.NoError(t, err)
	_, err = uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: clerkID, Code: "sales", Name: "收银"})
	require.ErrorIs(t, err, biz.ErrCodeTaken)

	admin, err := repo.FindByID(t.Context(), adminID)
	require.NoError(t, err)
	assert.Equal(t, biz.CodeAdmin, admin.Code, "the system role is not changed")
}

// TestDeleteRole 检查删除：只有没有账号分着的自定义角色能删。
func TestDeleteRole(t *testing.T) {
	uc, repo := newUsecase()
	require.ErrorIs(t, deleteRole(t.Context(), uc, noSuchID), biz.ErrNotFound)
	require.ErrorIs(t, deleteRole(t.Context(), uc, adminID), biz.ErrNotEditable)
	require.ErrorIs(t, deleteRole(t.Context(), uc, appRole), biz.ErrNotEditable)

	repo.Assign(7, clerkID)
	require.ErrorIs(t, deleteRole(t.Context(), uc, clerkID), biz.ErrInUse)
	repo.Assign(7)
	require.NoError(t, deleteRole(t.Context(), uc, clerkID))
	require.ErrorIs(t, deleteRole(t.Context(), uc, clerkID), biz.ErrNotFound)
}

// TestSystemRoleName 检查系统角色的名字在返回时按请求的语言给，别的角色的名字不动。
func TestSystemRoleName(t *testing.T) {
	uc, repo := newUsecase()
	repo.Assign(7, clerkID, adminID)
	repo.Assign(8, clerkID)

	// ctx 里没有翻译器时是英文原文
	roles, err := uc.ListRoles(t.Context())
	require.NoError(t, err)
	require.Len(t, roles, 3)
	assert.Equal(t, []string{"Administrator", "店员", ""}, []string{roles[0].Name, roles[1].Name, roles[2].Name})

	admin, err := uc.GetRole(t.Context(), adminID)
	require.NoError(t, err)
	assert.Equal(t, "Administrator", admin.Name)
	_, err = uc.GetRole(t.Context(), noSuchID)
	require.ErrorIs(t, err, biz.ErrNotFound)

	byAccount, err := uc.ListAccountRoles(t.Context(), []uint64{7, 8, 9})
	require.NoError(t, err)
	require.Len(t, byAccount, 2)
	require.Len(t, byAccount[7], 2)
	assert.Equal(t, "Administrator", byAccount[7][0].Name, "the system role comes first")
	assert.Equal(t, "店员", byAccount[7][1].Name)
	require.Len(t, byAccount[8], 1)

	for id, want := range map[uint64]bool{7: true, 8: false, 9: false} {
		got, err := uc.IsAdmin(context.Background(), id)
		require.NoError(t, err)
		assert.Equal(t, want, got, "account %d", id)
	}
}

// TestStorageErrors 检查仓储的错误原样返回。
func TestStorageErrors(t *testing.T) {
	uc, repo := newUsecase()
	for op, call := range map[string]func() error{
		"list": func() error { _, err := uc.ListRoles(t.Context()); return err },
		"find": func() error { _, err := uc.GetRole(t.Context(), clerkID); return err },
		"save": func() error {
			_, err := uc.CreateRole(t.Context(), biz.CreateRoleParams{Code: "x", Name: "X"})
			return err
		},
		"update": func() error {
			_, err := uc.UpdateRole(t.Context(), biz.UpdateRoleParams{ID: clerkID, Code: "x", Name: "X"})
			return err
		},
		"delete":   func() error { return deleteRole(t.Context(), uc, clerkID) },
		"admin":    func() error { _, err := uc.IsAdmin(t.Context(), 1); return err },
		"accounts": func() error { _, err := uc.ListAccountRoles(t.Context(), []uint64{1}); return err },
	} {
		repo.FailOn = op
		assert.ErrorIs(t, call(), biztest.ErrStorage, op)
	}
	repo.FailOn = "find"
	assert.ErrorIs(t, deleteRole(t.Context(), uc, clerkID), biztest.ErrStorage, "delete cannot check the type")
}

// deleteRole 按服务层的顺序先读角色，再执行删除。
func deleteRole(ctx context.Context, uc *biz.RoleUsecase, id uint64) error {
	role, err := uc.GetRole(ctx, id)
	if err != nil {
		return err
	}
	return uc.DeleteRole(ctx, role)
}
