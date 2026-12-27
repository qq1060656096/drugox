package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz/biztest"
)

// at 是测试里业务规则用的当前时间。
var at = time.Date(2026, 12, 26, 3, 0, 0, 0, time.UTC)

// newService 返回用内存仓储的 EmployeeService，里面有一个管理员员工，一并返回。
func newService() (*EmployeeService, *biztest.Store, biz.Employee) {
	store := biztest.NewStore()
	boss := store.Add(biz.Employee{Name: "Boss", LoginName: "boss", CreatedAt: at, UpdatedAt: at})
	store.Assign(boss.AccountID, biztest.AdminRole)
	uc := biz.NewEmployeeUsecase(store, biz.WithClock(func() time.Time { return at }))
	return NewEmployeeService(uc, store, store, store), store, boss
}

// TestEmployeeService 走一遍建、改、查、停用启用、分角色、删，检查输出的字段。
func TestEmployeeService(t *testing.T) {
	svc, _, boss := newService()
	ctx := iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1"))

	created, err := svc.CreateEmployee(ctx, &CreateEmployeeInput{
		LoginName: "Wang", Password: "correct horse 1", Name: " 王伟 ", Position: "店员",
	})
	require.NoError(t, err)
	body, err := json.Marshal(created)
	require.NoError(t, err)
	assert.JSONEq(t, `{"employee_id":2,"account_id":102,"account_code":"00000001","login_name":"wang","status":1,
		"name":"王伟","mobile":"","email":"","position":"店员","roles":[],
		"created_at":"2026-12-26T03:00:00Z","updated_at":"2026-12-26T03:00:00Z"}`, string(body))

	got, err := svc.GetEmployee(ctx, created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, got)

	updated, err := svc.UpdateEmployee(ctx, &UpdateEmployeeInput{ID: created.ID, Name: "王", Mobile: "13800138000", Email: "W@x.com"})
	require.NoError(t, err)
	assert.Equal(t, "王", updated.Name)
	assert.Equal(t, "13800138000", updated.Mobile)
	assert.Equal(t, "w@x.com", updated.Email)

	disabled, err := svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: created.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.EqualValues(t, 2, disabled.Status)
	enabled, err := svc.EnableEmployee(ctx, &EnableEmployeeInput{ID: created.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.EqualValues(t, 1, enabled.Status)

	roled, err := svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{
		ID: created.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{biztest.ClerkRole, biztest.AdminRole},
	})
	require.NoError(t, err)
	assert.Equal(t, []RoleOutput{
		{ID: biztest.AdminRole, Code: "admin", Name: "Administrator"},
		{ID: biztest.ClerkRole, Code: "clerk", Name: "店员"},
	}, roled.Roles)
	body, err = json.Marshal(roled.Roles[1])
	require.NoError(t, err)
	assert.JSONEq(t, `{"role_id":2,"code":"clerk","name":"店员"}`, string(body))

	list, err := svc.ListEmployees(ctx, &ListEmployeesInput{})
	require.NoError(t, err)
	assert.Equal(t, int64(2), list.Total)
	assert.Equal(t, []int{1, 20}, []int{list.Page, list.Size})
	require.Len(t, list.Items, 2)
	assert.Equal(t, *roled, list.Items[0], "newest first")

	require.NoError(t, svc.DeleteEmployee(ctx, &DeleteEmployeeInput{ID: created.ID, OperatorID: boss.AccountID}))
	_, err = svc.GetEmployee(ctx, created.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

// TestEmptyList 检查没有员工的那一页 items 是空数组，不是 null。
func TestEmptyList(t *testing.T) {
	svc, _, _ := newService()
	list, err := svc.ListEmployees(iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1")), &ListEmployeesInput{Page: 9})
	require.NoError(t, err)
	body, err := json.Marshal(list)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[],"total":1,"page":9,"size":20}`, string(body))
}

// TestErrors 检查各个方法把错误原样返回。
func TestErrors(t *testing.T) {
	svc, store, boss := newService()
	ctx := iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1"))

	var invalid *mvalid.Error
	_, err := svc.CreateEmployee(ctx, &CreateEmployeeInput{})
	require.ErrorAs(t, err, &invalid)
	_, err = svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorAs(t, err, &invalid)
	_, err = svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorIs(t, err, biz.ErrCannotChangeSelf)

	clerk := store.Add(biz.Employee{Name: "Clerk", LoginName: "clerk"})
	for op, call := range map[string]func() error{
		"save": func() error {
			_, err := svc.CreateEmployee(ctx, &CreateEmployeeInput{LoginName: "li", Password: "correct horse 1", Name: "li"})
			return err
		},
		"update": func() error {
			_, err := svc.UpdateEmployee(ctx, &UpdateEmployeeInput{ID: boss.ID, Name: "x"})
			return err
		},
		"find":     func() error { _, err := svc.GetEmployee(ctx, boss.ID); return err },
		"list":     func() error { _, err := svc.ListEmployees(ctx, &ListEmployeesInput{}); return err },
		"accounts": func() error { _, err := svc.GetEmployee(ctx, boss.ID); return err },
		"disable": func() error {
			_, err := svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID})
			return err
		},
		"enable": func() error {
			_, err := svc.EnableEmployee(ctx, &EnableEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID})
			return err
		},
		"delete": func() error {
			return svc.DeleteEmployee(ctx, &DeleteEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID})
		},
		"roles": func() error {
			_, err := svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: clerk.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{}})
			return err
		},
		"account_roles": func() error { _, err := svc.GetEmployee(ctx, boss.ID); return err },
	} {
		store.FailOn = op
		assert.ErrorIs(t, call(), biztest.ErrStorage, op)
	}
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
	uc := biz.NewEmployeeUsecase(store)
	svc := NewEmployeeService(uc, accounts, store, store)
	_, err := svc.CreateEmployee(iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1")), &CreateEmployeeInput{
		LoginName: "wang", Password: "password", Name: "Wang",
	})
	require.ErrorIs(t, err, biz.ErrLoginNameTaken)
}

// memoryService 使用空的内存仓储。
func memoryService() (*EmployeeService, *biztest.Store) {
	store := biztest.NewStore()
	uc := biz.NewEmployeeUsecase(store, biz.WithClock(func() time.Time { return at }))
	return NewEmployeeService(uc, store, store, store), store
}

// TestCreateEmployee 检查密码哈希、查重和创建失败时的错误。
func TestCreateEmployee(t *testing.T) {
	svc, store := memoryService()
	ctx := iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1"))
	in := &CreateEmployeeInput{LoginName: " Wang ", Name: "Wang", Password: "correct horse 1"}
	e, err := svc.CreateEmployee(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, "wang", e.LoginName)
	assert.EqualValues(t, accountbiz.StatusEnabled, e.Status)
	assert.NotEmpty(t, e.AccountCode)
	assert.Empty(t, e.Roles)
	assert.Equal(t, at, e.CreatedAt)
	assert.True(t, iauth.CheckPassword(store.PasswordHashes[e.AccountID], in.Password))
	in.LoginName = "WANG"
	_, err = svc.CreateEmployee(ctx, in)
	require.ErrorIs(t, err, biz.ErrLoginNameTaken)
	in.LoginName = "li"
	for _, op := range []string{"login", "save"} {
		store.FailOn = op
		_, err = svc.CreateEmployee(ctx, in)
		require.ErrorIs(t, err, biztest.ErrStorage)
	}
}

// TestReadEmployees 检查读出来的员工填上账号和角色、分页的默认值，账号刚没了的员工当成不存在。
func TestReadEmployees(t *testing.T) {
	svc, store := memoryService()
	ctx := iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1"))
	first := store.Add(biz.Employee{Name: "First", LoginName: "first"})
	second := store.Add(biz.Employee{Name: "Second", LoginName: "second"})
	store.Assign(first.AccountID, biztest.ClerkRole)

	e, err := svc.GetEmployee(ctx, first.ID)
	require.NoError(t, err)
	assert.Equal(t, "first", e.LoginName)
	require.Len(t, e.Roles, 1)
	assert.Equal(t, biztest.ClerkRole, e.Roles[0].ID)

	page, err := svc.ListEmployees(ctx, &ListEmployeesInput{})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 20}, []int{page.Page, page.Size})
	assert.Equal(t, int64(2), page.Total)
	require.Len(t, page.Items, 2)
	assert.Equal(t, second.ID, page.Items[0].ID, "newest first")
	require.Len(t, page.Items[1].Roles, 1)

	page, err = svc.ListEmployees(ctx, &ListEmployeesInput{Page: 9})
	require.NoError(t, err)
	assert.Empty(t, page.Items)
	_, err = svc.ListEmployees(ctx, &ListEmployeesInput{Size: 101})
	require.ErrorAs(t, err, new(*mvalid.Error))

	store.DropAccount(first.AccountID)
	_, err = svc.GetEmployee(ctx, first.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
	page, err = svc.ListEmployees(ctx, &ListEmployeesInput{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, second.ID, page.Items[0].ID)
}

// TestChangeEmployee 检查停用、启用、删除、改角色检查操作人，返回改完的员工。
func TestChangeEmployee(t *testing.T) {
	svc, store := memoryService()
	ctx := iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "1"))
	boss := store.Add(biz.Employee{Name: "Boss", LoginName: "boss"})
	store.Assign(boss.AccountID, biztest.AdminRole)
	clerk := store.Add(biz.Employee{Name: "Clerk", LoginName: "clerk"})

	e, err := svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.EqualValues(t, accountbiz.StatusDisabled, e.Status)
	e, err = svc.EnableEmployee(ctx, &EnableEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	assert.EqualValues(t, accountbiz.StatusEnabled, e.Status)

	e, err = svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: clerk.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{biztest.ClerkRole}})
	require.NoError(t, err)
	require.Len(t, e.Roles, 1)
	e, err = svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: clerk.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{}})
	require.NoError(t, err, "an empty list removes every role")
	assert.Empty(t, e.Roles)

	_, err = svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorIs(t, err, biz.ErrCannotChangeSelf)
	_, err = svc.EnableEmployee(ctx, &EnableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.NoError(t, err)
	_, err = svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: boss.ID, OperatorID: clerk.AccountID})
	require.ErrorIs(t, err, biz.ErrAdminRequired)

	require.NoError(t, svc.DeleteEmployee(ctx, &DeleteEmployeeInput{ID: clerk.ID, OperatorID: boss.AccountID}))
	_, err = svc.GetEmployee(ctx, clerk.ID)
	require.ErrorIs(t, err, biz.ErrNotFound)
}
