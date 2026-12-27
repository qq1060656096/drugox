package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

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
	uc := biz.NewEmployeeUsecase(store, store, store, biz.WithClock(func() time.Time { return at }))
	return NewEmployeeService(uc), store, boss
}

// TestEmployeeService 走一遍建、改、查、停用启用、分角色、删，检查输出的字段。
func TestEmployeeService(t *testing.T) {
	svc, _, boss := newService()
	ctx := iscope.WithMemoryRepositories(t.Context())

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
	list, err := svc.ListEmployees(iscope.WithMemoryRepositories(t.Context()), &ListEmployeesInput{Page: 9})
	require.NoError(t, err)
	body, err := json.Marshal(list)
	require.NoError(t, err)
	assert.JSONEq(t, `{"items":[],"total":1,"page":9,"size":20}`, string(body))
}

// TestErrors 检查各个方法把错误原样返回。
func TestErrors(t *testing.T) {
	svc, store, boss := newService()
	ctx := iscope.WithMemoryRepositories(t.Context())

	var invalid *mvalid.Error
	_, err := svc.CreateEmployee(ctx, &CreateEmployeeInput{})
	require.ErrorAs(t, err, &invalid)
	_, err = svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorAs(t, err, &invalid)
	_, err = svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
	require.ErrorIs(t, err, biz.ErrCannotChangeSelf)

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
			_, err := svc.DisableEmployee(ctx, &DisableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
			return err
		},
		"enable": func() error {
			_, err := svc.EnableEmployee(ctx, &EnableEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
			return err
		},
		"delete": func() error {
			return svc.DeleteEmployee(ctx, &DeleteEmployeeInput{ID: boss.ID, OperatorID: boss.AccountID})
		},
		"roles": func() error {
			_, err := svc.SetEmployeeRoles(ctx, &SetEmployeeRolesInput{ID: boss.ID, OperatorID: boss.AccountID, RoleIDs: []uint64{}})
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
	uc := biz.NewEmployeeUsecase(store, accounts, store)
	svc := NewEmployeeService(uc)
	_, err := svc.CreateEmployee(iscope.WithMemoryRepositories(t.Context()), &CreateEmployeeInput{
		LoginName: "wang", Password: "password", Name: "Wang",
	})
	require.ErrorIs(t, err, biz.ErrLoginNameTaken)
}
