package biz_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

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
	return biz.NewEmployeeUsecase(store, biz.WithClock(func() time.Time { return at })), store
}

// create 返回建员工的参数，登录名是 loginName。
func create(loginName string) biz.CreateEmployeeParams {
	return biz.CreateEmployeeParams{LoginName: loginName, Password: password, Name: "Wang"}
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

// TestCreateForAccount 检查为已有账号保存资料，不创建第二个账号。
func TestCreateForAccount(t *testing.T) {
	uc, store := newUsecase()
	e, err := uc.CreateForAccount(t.Context(), biz.CreateForAccountParams{TenantID: 1, AccountID: 27, Name: "Wang", Now: at})
	require.NoError(t, err)
	assert.Equal(t, uint64(27), e.AccountID)
	assert.Equal(t, "Wang", e.Name)
	assert.Equal(t, at, e.CreatedAt)
	assert.Empty(t, store.PasswordHashes)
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
	assert.Equal(t, added.AccountID, e.AccountID, "the account stays")
	assert.Equal(t, at, e.UpdatedAt)

	_, err = uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{ID: added.ID, Name: " ", Mobile: "1", Email: "x"})
	assert.Equal(t, map[string]string{"name": "required", "mobile": "mobile", "email": "email"}, invalid(t, err))
	_, err = uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{ID: 99, Name: "Li"})
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestSetEmployeeRolesInvalid 检查改角色的参数：要传 role_ids，最多 100 个，都是正数。
func TestSetEmployeeRolesInvalid(t *testing.T) {
	ctx := context.Background()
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
		err := (biz.SetEmployeeRolesParams{RoleIDs: ids}).Validate(ctx)
		var ve *mvalid.Error
		assert.ErrorAs(t, err, &ve, name)
	}
}
