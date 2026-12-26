package biz_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz/biztest"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)

// password 是测试里账号的密码。
const password = "correct horse 1"

// newUsecase 返回用内存仓储的 EmployeeUsecase。
func newUsecase() (*biz.EmployeeUsecase, *biztest.Store) {
	store := biztest.NewStore()
	return biz.NewEmployeeUsecase(store, store, store, biz.WithClock(func() time.Time { return at })), store
}

// create 返回建员工的参数，登录名是 loginName。
func create(loginName string) biz.CreateEmployeeParams {
	return biz.CreateEmployeeParams{LoginName: loginName, Password: password, Name: "Wang"}
}

// admin 在 store 里放一个管理员员工。
func admin(store *biztest.Store) biz.Employee {
	e := store.Add(biz.Employee{Name: "Boss", LoginName: "boss"})
	store.Assign(e.AccountID, biztest.AdminRole)
	return e
}

// invalid 断言 err 是校验错误，返回出错的字段和规则。
func invalid(t *testing.T, err error) map[string]string {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	fields := map[string]string{}
	for _, f := range ve.Fields {
		require.NotContains(t, fields, f.Field, "one problem per field")
		fields[f.Field] = f.Rule
	}
	return fields
}

// TestNewEmployee 检查整理：登录名的三种、手机号、邮箱和首尾空白。
func TestNewEmployee(t *testing.T) {
	for _, tt := range []struct {
		raw, loginName string
		loginNameType  int8
	}{
		{" +86 138-0013-8000 ", "13800138000", accountbiz.LoginNameMobile},
		{"138 0013 8000", "13800138000", accountbiz.LoginNameMobile},
		{"  Wang@Example.COM ", "wang@example.com", accountbiz.LoginNameEmail},
		{"  Wang.Wei ", "wang.wei", accountbiz.LoginNameCustom},
		{"12345", "12345", accountbiz.LoginNameCustom},
	} {
		e, err := biz.NewEmployee(context.Background(), create(tt.raw), at)
		require.NoError(t, err, tt.raw)
		assert.Equal(t, tt.loginName, e.LoginName, tt.raw)
		assert.Equal(t, tt.loginNameType, e.LoginNameType, tt.raw)
	}

	p := create("wang")
	p.Name, p.Mobile, p.Email, p.Position = "  王伟 ", " +86 139-0013-9000 ", " Wang@Example.com ", "  经理 "
	e, err := biz.NewEmployee(context.Background(), p, at)
	require.NoError(t, err)
	assert.Equal(t, &biz.Employee{
		LoginName: "wang", LoginNameType: accountbiz.LoginNameCustom,
		Name: "王伟", Mobile: "13900139000", Email: "wang@example.com", Position: "经理",
		CreatedAt: at, UpdatedAt: at,
	}, e)

	p.Mobile, p.Email, p.Position = "  ", "", ""
	e, err = biz.NewEmployee(context.Background(), p, at)
	require.NoError(t, err)
	assert.Empty(t, e.Mobile)
	assert.Empty(t, e.Email)
}

// TestNewEmployeeInvalid 检查每项的限制。
func TestNewEmployeeInvalid(t *testing.T) {
	_, err := biz.NewEmployee(context.Background(), biz.CreateEmployeeParams{}, at)
	assert.Equal(t, map[string]string{"login_name": "required", "password": "required", "name": "required"}, invalid(t, err))

	for _, tt := range []struct {
		name        string
		change      func(*biz.CreateEmployeeParams)
		field, rule string
	}{
		{"blank name", func(p *biz.CreateEmployeeParams) { p.Name = "   " }, "name", "required"},
		{"long name", func(p *biz.CreateEmployeeParams) { p.Name = strings.Repeat("王", 65) }, "name", "max"},
		{"long position", func(p *biz.CreateEmployeeParams) { p.Position = strings.Repeat("x", 129) }, "position", "max"},
		{"long login name", func(p *biz.CreateEmployeeParams) { p.LoginName = strings.Repeat("x", 129) }, "login_name", "max"},
		{"bad email login name", func(p *biz.CreateEmployeeParams) { p.LoginName = "a@@b" }, "login_name", "email"},
		{"bad mobile", func(p *biz.CreateEmployeeParams) { p.Mobile = "123" }, "mobile", "mobile"},
		{"bad email", func(p *biz.CreateEmployeeParams) { p.Email = "wang" }, "email", "email"},
		{"short password", func(p *biz.CreateEmployeeParams) { p.Password = "1234567" }, "password", "min"},
		{"long password", func(p *biz.CreateEmployeeParams) { p.Password = strings.Repeat("x", 73) }, "password", "max"},
	} {
		p := create("wang")
		tt.change(&p)
		_, err := biz.NewEmployee(context.Background(), p, at)
		assert.Equal(t, map[string]string{tt.field: tt.rule}, invalid(t, err), tt.name)
	}

	p := create("wang")
	p.Name = strings.Repeat("王", 64)
	p.Position = strings.Repeat("x", 128)
	_, err = biz.NewEmployee(context.Background(), p, at)
	require.NoError(t, err, "the limits count characters")
}

// TestCreateEmployee 检查建员工：密码存哈希，返回带上账号；登录名占了不能建。
func TestCreateEmployee(t *testing.T) {
	uc, store := newUsecase()
	ctx := context.Background()

	e, err := uc.CreateEmployee(ctx, create(" Wang "))
	require.NoError(t, err)
	assert.Equal(t, "wang", e.LoginName)
	assert.Equal(t, accountbiz.StatusEnabled, e.Status)
	assert.NotEmpty(t, e.AccountCode)
	assert.Empty(t, e.Roles)
	assert.Equal(t, at, e.CreatedAt)
	assert.True(t, iauth.CheckPassword(store.PasswordHashes[e.AccountID], password))

	_, err = uc.CreateEmployee(ctx, create("WANG"))
	require.ErrorIs(t, err, biz.ErrLoginNameTaken)

	_, err = uc.CreateEmployee(ctx, biz.CreateEmployeeParams{})
	invalid(t, err)

	store.FailOn = "save"
	_, err = uc.CreateEmployee(ctx, create("li"))
	require.ErrorIs(t, err, biztest.ErrStorage, "the error of the insert is returned when the name is free")
	store.FailOn = "login"
	_, err = uc.CreateEmployee(ctx, create("li"))
	require.ErrorIs(t, err, biztest.ErrStorage)
}

// racing 在第一次按登录名查时说没人用，之后插入撞上唯一键。
type racing struct {
	*biztest.Store
	checked bool
}

// FindForLogin 第一次说找不到，之后照实查。
func (r *racing) FindForLogin(ctx context.Context, loginName string) (*accountbiz.Account, error) {
	if !r.checked {
		r.checked = true
		return nil, accountbiz.ErrNotFound
	}
	return r.Store.FindForLogin(ctx, loginName)
}

// TestCreateEmployeeRace 检查查过以后别人刚用了同一个登录名：插入失败后再查一次，返回 ErrLoginNameTaken。
func TestCreateEmployeeRace(t *testing.T) {
	store := biztest.NewStore()
	store.Add(biz.Employee{LoginName: "wang"})
	accounts := &racing{Store: store}
	uc := biz.NewEmployeeUsecase(store, accounts, store)
	_, err := uc.CreateEmployee(context.Background(), create("wang"))
	require.ErrorIs(t, err, biz.ErrLoginNameTaken)
}

// TestUpdateEmployee 检查修改：整理、校验和不存在。
func TestUpdateEmployee(t *testing.T) {
	uc, store := newUsecase()
	ctx := context.Background()
	added := store.Add(biz.Employee{Name: "Wang", LoginName: "wang", Mobile: "13800138000", CreatedAt: at})

	e, err := uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{ID: added.ID, Name: " Li ", Email: "Li@Example.com"})
	require.NoError(t, err)
	assert.Equal(t, "Li", e.Name)
	assert.Equal(t, "li@example.com", e.Email)
	assert.Empty(t, e.Mobile, "the whole profile is replaced")
	assert.Equal(t, "wang", e.LoginName, "the login name stays")
	assert.Equal(t, at, e.UpdatedAt)

	_, err = uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{ID: added.ID, Name: " ", Mobile: "1", Email: "x"})
	assert.Equal(t, map[string]string{"name": "required", "mobile": "mobile", "email": "email"}, invalid(t, err))
	_, err = uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{ID: 99, Name: "Li"})
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestReadEmployees 检查读出来的员工填上账号和角色、分页的默认值，账号刚没了的员工当成不存在。
func TestReadEmployees(t *testing.T) {
	uc, store := newUsecase()
	ctx := context.Background()
	first := store.Add(biz.Employee{Name: "First", LoginName: "first"})
	second := store.Add(biz.Employee{Name: "Second", LoginName: "second"})
	store.Assign(first.AccountID, biztest.ClerkRole)

	e, err := uc.GetEmployee(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "first", e.LoginName)
	require.Len(t, e.Roles, 1)
	assert.Equal(t, biztest.ClerkRole, e.Roles[0].ID)

	page, err := uc.ListEmployees(ctx, biz.ListEmployeesParams{})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 20}, []int{page.Page, page.Size})
	assert.Equal(t, int64(2), page.Total)
	require.Len(t, page.Items, 2)
	assert.Equal(t, second.ID, page.Items[0].ID, "newest first")
	require.Len(t, page.Items[1].Roles, 1)

	page, err = uc.ListEmployees(ctx, biz.ListEmployeesParams{Page: 9})
	require.NoError(t, err)
	assert.Empty(t, page.Items)
	_, err = uc.ListEmployees(ctx, biz.ListEmployeesParams{Size: 101})
	assert.Equal(t, map[string]string{"size": "max"}, invalid(t, err))

	store.DropAccount(first.AccountID)
	_, err = uc.GetEmployee(ctx, first.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	page, err = uc.ListEmployees(ctx, biz.ListEmployeesParams{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, second.ID, page.Items[0].ID)
}

// TestChangeEmployee 检查停用、启用、删除、改角色把操作人交给仓储，返回改完的员工。
func TestChangeEmployee(t *testing.T) {
	uc, store := newUsecase()
	ctx := context.Background()
	boss := admin(store)
	clerk := store.Add(biz.Employee{Name: "Clerk", LoginName: "clerk"})

	e, err := uc.DisableEmployee(ctx, biz.DisableEmployeeParams{ID: clerk.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.Equal(t, accountbiz.StatusDisabled, e.Status)
	e, err = uc.EnableEmployee(ctx, biz.EnableEmployeeParams{ID: clerk.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.Equal(t, accountbiz.StatusEnabled, e.Status)

	e, err = uc.SetEmployeeRoles(ctx, biz.SetEmployeeRolesParams{ID: clerk.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{biztest.ClerkRole}})
	require.NoError(t, err)
	require.Len(t, e.Roles, 1)
	e, err = uc.SetEmployeeRoles(ctx, biz.SetEmployeeRolesParams{ID: clerk.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{}})
	require.NoError(t, err, "an empty list removes every role")
	assert.Empty(t, e.Roles)

	_, err = uc.DisableEmployee(ctx, biz.DisableEmployeeParams{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorIs(t, err, biz.ErrCannotChangeSelf)
	_, err = uc.EnableEmployee(ctx, biz.EnableEmployeeParams{ID: boss.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	_, err = uc.DisableEmployee(ctx, biz.DisableEmployeeParams{ID: boss.ID, OperatorID: clerk.AccountID})
	require.ErrorIs(t, err, biz.ErrAdminRequired)

	require.NoError(t, uc.DeleteEmployee(ctx, biz.DeleteEmployeeParams{ID: clerk.ID, OperatorID: boss.AccountID}))
	_, err = uc.GetEmployee(ctx, clerk.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestSetEmployeeRolesInvalid 检查改角色的参数：要传 role_ids，最多 100 个，都是正数。
func TestSetEmployeeRolesInvalid(t *testing.T) {
	uc, store := newUsecase()
	ctx := context.Background()
	boss := admin(store)
	for name, ids := range map[string][]uint64{
		"missing": nil,
		"many":    make([]uint64, 101),
		"zero":    {0},
		"too big": {1 << 63},
	} {
		if name == "many" {
			for i := range ids {
				ids[i] = uint64(i + 1)
			}
		}
		_, err := uc.SetEmployeeRoles(ctx, biz.SetEmployeeRolesParams{ID: boss.ID, OperatorID: boss.AccountID, RoleIDs: ids})
		var ve *mvalid.Error
		assert.ErrorAs(t, err, &ve, name)
	}
}
