package data_test

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope/iscopetest"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
	oauthbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	oauthdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
)

// start 是测试里建员工的时间，later 是之后改的时间，都精确到微秒。
var (
	start = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)
	later = start.Add(time.Hour)
)

// fixture 是连着临时库的员工仓储，和查账号、角色、refresh token 用的别的模块的仓储。
type fixture struct {
	repo     biz.EmployeeRepo
	dbs      *mdb.Manager
	accounts *accountbiz.AccountUsecase
	roles    rolesbiz.RoleRepo
	tokens   oauthbiz.RefreshTokenRepo

	adminRoles map[uint64]uint64 // 租户 ID → 系统角色 ID
}

// newFixture 建一个公共库和两个业务库，放三个租户。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return &fixture{
		repo:       data.NewEmployeeRepo(),
		dbs:        dbs,
		accounts:   accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()),
		roles:      rolesdata.NewRoleRepo(),
		tokens:     oauthdata.NewRefreshTokenRepo(),
		adminRoles: map[uint64]uint64{},
	}
}

// service 为涉及多个模块的操作组装真实服务。
func (f *fixture) service(now time.Time) *service.EmployeeService {
	uc := biz.NewEmployeeUsecase(f.repo, biz.WithClock(func() time.Time { return now }))
	return service.NewEmployeeService(uc, f.accounts, rolesbiz.NewRoleUsecase(f.roles), oauthbiz.NewSessionUsecase(oauthdata.NewSessionRepo()))
}

func (f *fixture) disable(ctx context.Context, operatorID, id uint64, now time.Time) (*service.EmployeeOutput, error) {
	return f.service(now).DisableEmployee(iscope.WithManager(ctx, f.dbs), &service.DisableEmployeeInput{ID: id, OperatorID: operatorID})
}

func (f *fixture) enable(ctx context.Context, operatorID, id uint64, now time.Time) (*service.EmployeeOutput, error) {
	return f.service(now).EnableEmployee(iscope.WithManager(ctx, f.dbs), &service.EnableEmployeeInput{ID: id, OperatorID: operatorID})
}

func (f *fixture) delete(ctx context.Context, operatorID, id uint64, now time.Time) error {
	return f.service(now).DeleteEmployee(iscope.WithManager(ctx, f.dbs), &service.DeleteEmployeeInput{ID: id, OperatorID: operatorID})
}

func (f *fixture) setRoles(ctx context.Context, operatorID, id uint64, roleIDs []uint64, now time.Time) (*service.EmployeeOutput, error) {
	return f.service(now).SetEmployeeRoles(iscope.WithManager(ctx, f.dbs), &service.SetEmployeeRolesInput{ID: id, OperatorID: operatorID, RoleIDs: roleIDs})
}

// save 用工厂 biz.NewEmployee 造一个员工，登录名是 loginName，存进 ctx 的租户。
func (f *fixture) save(t *testing.T, ctx context.Context, loginName string) *biz.Employee {
	t.Helper()
	e, err := biz.NewEmployee(ctx, biz.CreateEmployeeParams{LoginName: loginName, Password: "correct horse 1", Name: loginName}, start)
	require.NoError(t, err)
	saved, err := f.create(ctx, e, "hash-of-"+loginName)
	require.NoError(t, err)
	return saved
}

// assign 把角色 roleIDs 分给租户 tenantID 的账号 accountID。
func (f *fixture) assign(t *testing.T, tenantID, accountID uint64, roleIDs ...uint64) {
	t.Helper()
	roles := rolesbiz.NewRoleUsecase(f.roles)
	require.NoError(t, iscope.Public.Transaction(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) error {
		if err := roles.LockAssignments(ctx, tenantID); err != nil {
			return err
		}
		return roles.SetAccountRoles(ctx, tenantID, accountID, roleIDs, start)
	}))
}

// admin 在租户 tenantID 建一个管理员员工，这家还没有系统角色时先建。
func (f *fixture) admin(t *testing.T, tenantID uint64, loginName string) *biz.Employee {
	t.Helper()
	roleID, ok := f.adminRoles[tenantID]
	if !ok {
		require.NoError(t, iscope.Public.Transaction(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) (err error) {
			roleID, err = rolesbiz.NewRoleUsecase(f.roles).CreateAdmin(ctx, tenantID, start)
			return err
		}))
		f.adminRoles[tenantID] = roleID
	}
	e := f.save(t, idbtest.Context(t, tenantID), loginName)
	f.assign(t, tenantID, e.AccountID, roleID)
	return e
}

// login 给账号存一张 refresh token，返回它的哈希。
func (f *fixture) login(t *testing.T, tenantID, accountID uint64) string {
	t.Helper()
	hash := fmt.Sprintf("%064d", accountID)
	err := iscope.Public.Use(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) error {
		_, err := f.tokens.Save(ctx, &oauthbiz.RefreshToken{
			TokenHash: hash, TenantID: tenantID, AccountID: accountID, ChainID: fmt.Sprintf("%026d", accountID),
			ExpiresAt: later.Add(time.Hour), CreatedAt: start,
		})
		return err
	})
	require.NoError(t, err)
	return hash
}

// lateLogin 给账号再存一张 refresh token，和 login 存的、和别的 mark 存的都不重复，返回它的哈希。
func (f *fixture) lateLogin(t *testing.T, tenantID, accountID uint64, mark string) string {
	t.Helper()
	hash := strings.Repeat(mark, 64)
	err := iscope.Public.Use(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) error {
		_, err := f.tokens.Save(ctx, &oauthbiz.RefreshToken{
			TokenHash: hash, TenantID: tenantID, AccountID: accountID, ChainID: strings.Repeat(mark, 26),
			ExpiresAt: later.Add(time.Hour), CreatedAt: start,
		})
		return err
	})
	require.NoError(t, err)
	return hash
}

// revoked 报告哈希是 hash 的 refresh token 作废了没有。
func (f *fixture) revoked(t *testing.T, hash string) bool {
	t.Helper()
	var token *oauthbiz.RefreshToken
	err := iscope.Public.Use(iscope.WithManager(t.Context(), f.dbs), func(ctx context.Context) error {
		var err error
		token, err = f.tokens.FindByHash(ctx, hash)
		return err
	})
	require.NoError(t, err)
	return token.RevokedAt != nil
}

// account 读租户 tenantID 的账号。
func (f *fixture) account(t *testing.T, tenantID, id uint64) *accountbiz.Account {
	t.Helper()
	var a *accountbiz.Account
	err := iscope.Public.Use(iscope.WithManager(idbtest.Context(t, tenantID), f.dbs), func(ctx context.Context) error {
		var err error
		a, err = f.accounts.GetAccount(ctx, id)
		return err
	})
	require.NoError(t, err)
	return a
}

// assigned 返回租户 tenantID 的账号分到的角色 ID。
func (f *fixture) assigned(t *testing.T, tenantID, accountID uint64) []uint64 {
	t.Helper()
	var byAccount map[uint64][]*rolesbiz.Role
	err := iscope.Public.Use(iscope.WithManager(idbtest.Context(t, tenantID), f.dbs), func(ctx context.Context) error {
		var err error
		byAccount, err = f.roles.ListByAccounts(ctx, []uint64{accountID})
		return err
	})
	require.NoError(t, err)
	ids := []uint64{}
	for _, r := range byAccount[accountID] {
		ids = append(ids, r.ID)
	}
	return ids
}

// names 返回员工的姓名。
func names(employees []*biz.Employee) []string {
	out := []string{}
	for _, e := range employees {
		out = append(out, e.Name)
	}
	return out
}

// TestSaveAndRead 检查建员工同时建账号，读、分页和修改，以及别家租户看不到。
func TestSaveAndRead(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")

		e := f.save(t, ctx, "wang@example.com")
		require.NotZero(t, e.ID)
		require.NotZero(t, e.AccountID)
		a := f.account(t, 1, e.AccountID)
		assert.Equal(t, accountbiz.TypeInternal, a.Type)
		assert.Equal(t, "wang@example.com", a.LoginName)
		assert.Equal(t, accountbiz.LoginNameEmail, a.LoginNameType)
		assert.Equal(t, "hash-of-wang@example.com", a.PasswordHash)
		assert.Equal(t, accountbiz.StatusEnabled, a.Status)

		got, err := f.repo.FindByID(ctx, e.ID)
		require.NoError(t, err)
		assert.Equal(t, &biz.Employee{
			ID: e.ID, AccountID: e.AccountID, Name: "wang@example.com", CreatedAt: start, UpdatedAt: start,
		}, got, "empty contacts read back as empty strings, the account fields are not filled here")

		updated, err := f.repo.Update(ctx, &biz.Employee{
			ID: e.ID, Name: "王", Mobile: "13800138000", Email: "w@example.com", Position: "经理", UpdatedAt: later,
		})
		require.NoError(t, err)
		want := &biz.Employee{
			ID: e.ID, AccountID: e.AccountID, Name: "王", Mobile: "13800138000", Email: "w@example.com", Position: "经理",
			CreatedAt: start, UpdatedAt: later,
		}
		assert.Equal(t, want, updated)
		updated, err = f.repo.Update(ctx, &biz.Employee{ID: e.ID, Name: "王", UpdatedAt: later})
		require.NoError(t, err)
		assert.Empty(t, updated.Mobile, "empty strings are written")
		assert.Empty(t, updated.Position)

		f.save(t, ctx, "li")
		items, total, err := f.repo.List(ctx, 1, 1)
		require.NoError(t, err)
		assert.Equal(t, int64(2), total)
		assert.Equal(t, []string{"li"}, names(items), "newest first")
		items, _, err = f.repo.List(ctx, 2, 1)
		require.NoError(t, err)
		assert.Equal(t, []string{"王"}, names(items))

		// 2 号和 1 号在同一个公共库里
		other := mtenant.WithID(base, "2")
		items, total, err = f.repo.List(other, 1, 20)
		require.NoError(t, err)
		assert.Zero(t, total)
		assert.Empty(t, items)
		_, err = f.repo.FindByID(other, e.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, err = f.repo.Update(other, &biz.Employee{ID: e.ID, Name: "x", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotFound)
		got, err = f.repo.FindByID(ctx, e.ID)
		require.NoError(t, err)
		assert.Equal(t, "王", got.Name)
		_, err = f.repo.Update(ctx, &biz.Employee{ID: 999, Name: "x", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotFound)

		f.save(t, other, "li") // 别家能用同一个登录名
	})
}

// TestDuplicateLoginName 检查登录名撞上时整个事务回滚，不会多出员工。
func TestDuplicateLoginName(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		f.save(t, ctx, "wang")

		_, err := f.create(ctx, &biz.Employee{LoginName: "wang", Name: "again", CreatedAt: start}, "hash")
		require.Error(t, err)
		_, total, err := f.repo.List(ctx, 1, 20)
		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
	})
}

// TestDisableEnable 检查停用账号并作废它的登录，启用后登录不复活；不能停用自己。
func TestDisableEnable(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		boss := f.admin(t, 1, "boss")
		clerk := f.save(t, ctx, "clerk")
		token, bossToken := f.login(t, 1, clerk.AccountID), f.login(t, 1, boss.AccountID)

		got, err := f.disable(ctx, boss.AccountID, clerk.ID, later)
		require.NoError(t, err)
		assert.Equal(t, clerk.ID, got.ID)
		assert.Equal(t, clerk.AccountID, got.AccountID)
		assert.Equal(t, accountbiz.StatusDisabled, f.account(t, 1, clerk.AccountID).Status)
		assert.True(t, f.revoked(t, token))
		assert.False(t, f.revoked(t, bossToken))
		_, err = f.disable(ctx, boss.AccountID, clerk.ID, later)
		require.NoError(t, err, "disabling again is not an error")

		// 停用那一刻正在用密码登录的请求，可能在停用之后才存下它的 refresh token：启用时再作废一次
		late := f.lateLogin(t, 1, clerk.AccountID, "a")
		_, err = f.enable(ctx, boss.AccountID, clerk.ID, later)
		require.NoError(t, err)
		assert.Equal(t, accountbiz.StatusEnabled, f.account(t, 1, clerk.AccountID).Status)
		assert.True(t, f.revoked(t, token), "enabling does not bring the old login back")
		assert.True(t, f.revoked(t, late), "enabling revokes a token saved while the account was disabled")

		current := f.lateLogin(t, 1, clerk.AccountID, "b")
		_, err = f.enable(ctx, boss.AccountID, clerk.ID, later)
		require.NoError(t, err)
		assert.False(t, f.revoked(t, current), "enabling an enabled account does not sign it out")

		_, err = f.disable(ctx, boss.AccountID, boss.ID, later)
		require.ErrorIs(t, err, biz.ErrCannotChangeSelf)
		assert.Equal(t, accountbiz.StatusEnabled, f.account(t, 1, boss.AccountID).Status)
		assert.False(t, f.revoked(t, bossToken))
		_, err = f.enable(ctx, boss.AccountID, boss.ID, later)
		require.NoError(t, err, "enabling yourself changes nothing and is allowed")
	})
}

// TestOperator 检查事务里复查操作人：要是启用的管理员，这在找员工之前；别家的管理员找不到这家的员工。
func TestOperator(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		boss, deputy := f.admin(t, 1, "boss"), f.admin(t, 1, "deputy")
		clerk := f.save(t, ctx, "clerk")

		refused := func(t *testing.T, operatorID, id uint64, want error) {
			t.Helper()
			_, err := f.disable(ctx, operatorID, id, later)
			require.ErrorIs(t, err, want, "disable")
			_, err = f.enable(ctx, operatorID, id, later)
			require.ErrorIs(t, err, want, "enable")
			require.ErrorIs(t, f.delete(ctx, operatorID, id, later), want, "delete")
			_, err = f.setRoles(ctx, operatorID, id, []uint64{f.adminRoles[1]}, later)
			require.ErrorIs(t, err, want, "set roles")
		}

		// 不是管理员
		refused(t, clerk.AccountID, deputy.ID, biz.ErrAdminRequired)
		refused(t, clerk.AccountID, 999, biz.ErrAdminRequired)
		// 别家的管理员
		stranger := f.admin(t, 2, "boss")
		refused(t, stranger.AccountID, clerk.ID, biz.ErrAdminRequired)
		_, err := f.disable(mtenant.WithID(base, "2"), stranger.AccountID, clerk.ID, later)
		require.ErrorIs(t, err, biz.ErrNotFound)
		// 员工不存在
		refused(t, boss.AccountID, 999, biz.ErrNotFound)
		assert.Equal(t, accountbiz.StatusEnabled, f.account(t, 1, deputy.AccountID).Status)
		assert.Empty(t, f.assigned(t, 1, clerk.AccountID))

		// 停用了的管理员：两个管理员互相停用时后一个在这里被挡住
		_, err = f.disable(ctx, boss.AccountID, deputy.ID, later)
		require.NoError(t, err)
		refused(t, deputy.AccountID, boss.ID, biz.ErrAdminRequired)
		assert.Equal(t, accountbiz.StatusEnabled, f.account(t, 1, boss.AccountID).Status)
	})
}

// TestConcurrentDisable 检查两个管理员同时互相停用：只有一个成功，这家还剩一个管理员。
func TestConcurrentDisable(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		a, b := f.admin(t, 1, "a"), f.admin(t, 1, "b")

		var wg sync.WaitGroup
		errs := make([]error, 2)
		for i, pair := range [][2]*biz.Employee{{a, b}, {b, a}} {
			wg.Go(func() {
				_, errs[i] = f.disable(ctx, pair[0].AccountID, pair[1].ID, later)
			})
		}
		wg.Wait()

		if errs[0] != nil {
			errs[0], errs[1] = errs[1], errs[0]
		}
		require.NoError(t, errs[0])
		require.ErrorIs(t, errs[1], biz.ErrAdminRequired)
	})
}

// TestDelete 检查删除员工、账号、登录和角色都在一起，删完同一个登录名能再建。
func TestDelete(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		boss, deputy := f.admin(t, 1, "boss"), f.admin(t, 1, "deputy")
		token := f.login(t, 1, deputy.AccountID)

		require.ErrorIs(t, f.delete(ctx, boss.AccountID, boss.ID, later), biz.ErrCannotChangeSelf)
		require.NoError(t, f.delete(ctx, boss.AccountID, deputy.ID, later))

		_, err := f.repo.FindByID(ctx, deputy.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)
		_, total, err := f.repo.List(ctx, 1, 20)
		require.NoError(t, err)
		assert.Equal(t, int64(1), total)
		_, err = f.accounts.GetAccount(ctx, deputy.AccountID)
		require.ErrorIs(t, err, accountbiz.ErrNotFound)
		assert.True(t, f.revoked(t, token))
		assert.Empty(t, f.assigned(t, 1, deputy.AccountID))
		require.ErrorIs(t, f.delete(ctx, boss.AccountID, deputy.ID, later), biz.ErrNotFound)
		_, err = f.repo.Update(ctx, &biz.Employee{ID: deputy.ID, Name: "x", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotFound)

		again := f.save(t, ctx, "deputy")
		assert.NotEqual(t, deputy.ID, again.ID)
	})
}

// failingRoles 在删除角色分配后模拟最后一步失败。
type failingRoles struct {
	service.Roles
	err error
}

func (r failingRoles) RemoveAccount(ctx context.Context, tenantID, accountID uint64) error {
	if err := r.Roles.RemoveAccount(ctx, tenantID, accountID); err != nil {
		return err
	}
	return r.err
}

// TestDeleteRollback 检查员工、账号、会话和角色分配共享同一个事务。
func TestDeleteRollback(t *testing.T) {
	f := newFixture(t)
	boss, deputy := f.admin(t, 1, "boss"), f.admin(t, 1, "deputy")
	token := f.login(t, 1, deputy.AccountID)
	before := f.assigned(t, 1, deputy.AccountID)
	require.NotEmpty(t, before)
	failure := errors.New("role removal failed")
	svc := service.NewEmployeeService(
		biz.NewEmployeeUsecase(f.repo, biz.WithClock(func() time.Time { return later })),
		f.accounts, failingRoles{Roles: rolesbiz.NewRoleUsecase(f.roles), err: failure},
		oauthbiz.NewSessionUsecase(oauthdata.NewSessionRepo()),
	)
	ctx := iscope.WithManager(idbtest.Context(t, 1), f.dbs)
	err := svc.DeleteEmployee(ctx, &service.DeleteEmployeeInput{ID: deputy.ID, OperatorID: boss.AccountID})
	require.ErrorIs(t, err, failure)

	got, err := svc.GetEmployee(ctx, deputy.ID)
	require.NoError(t, err)
	assert.Equal(t, deputy.AccountID, got.AccountID)
	assert.Equal(t, accountbiz.StatusEnabled, got.Status)
	assert.False(t, f.revoked(t, token))
	assert.Equal(t, before, f.assigned(t, 1, deputy.AccountID))
}

// TestSetRoles 检查整体替换角色；有别家的角色时什么都不改。
func TestSetRoles(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		boss := f.admin(t, 1, "boss")
		clerk := f.save(t, ctx, "clerk")
		newRole := func(tenantID uint64, code string) uint64 {
			ctx := mtenant.WithID(base, strconv.FormatUint(tenantID, 10))
			r, err := rolesbiz.NewRole(ctx, rolesbiz.CreateRoleParams{Code: code, Name: code}, start)
			require.NoError(t, err)
			saved, err := f.roles.Save(ctx, r)
			require.NoError(t, err)
			return saved.ID
		}
		sales, foreign := newRole(1, "sales"), newRole(2, "sales")

		got, err := f.setRoles(ctx, boss.AccountID, clerk.ID, []uint64{sales, sales}, later)
		require.NoError(t, err)
		assert.Equal(t, clerk.AccountID, got.AccountID)
		assert.Equal(t, []uint64{sales}, f.assigned(t, 1, clerk.AccountID))

		_, err = f.setRoles(ctx, boss.AccountID, clerk.ID, []uint64{sales, foreign}, later)
		require.ErrorIs(t, err, biz.ErrRoleNotFound)
		assert.Equal(t, []uint64{sales}, f.assigned(t, 1, clerk.AccountID), "nothing changes")

		_, err = f.setRoles(ctx, boss.AccountID, clerk.ID, []uint64{}, later)
		require.NoError(t, err)
		assert.Empty(t, f.assigned(t, 1, clerk.AccountID))

		_, err = f.setRoles(ctx, boss.AccountID, boss.ID, []uint64{}, later)
		require.ErrorIs(t, err, biz.ErrCannotChangeSelf)
		assert.Equal(t, []uint64{f.adminRoles[1]}, f.assigned(t, 1, boss.AccountID))
	})
}

// TestUnknownTenant 检查 ctx 里没有租户时什么都读写不到。
func TestUnknownTenant(t *testing.T) {
	f := newFixture(t)
	iscopetest.Public(t, f.dbs, func(base context.Context) {
		ctx := base
		_, err := f.create(ctx, &biz.Employee{LoginName: "wang", Name: "wang", CreatedAt: start}, "hash")
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.repo.FindByID(ctx, 1)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, _, err = f.repo.List(ctx, 1, 20)
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		_, err = f.repo.Update(ctx, &biz.Employee{ID: 1, Name: "x", UpdatedAt: later})
		require.ErrorIs(t, err, idb.ErrUnknownTenant)
		require.ErrorIs(t, f.delete(ctx, 1, 1, later), idb.ErrUnknownTenant)
	})
}

// create 和创建员工的服务一样，用公共库事务保存账号和员工。
func (f *fixture) create(ctx context.Context, e *biz.Employee, hash string) (*biz.Employee, error) {
	var saved *biz.Employee
	err := iscope.Public.Transaction(iscope.WithManager(ctx, f.dbs), func(ctx context.Context) error {
		tenantID, err := idb.TenantID(ctx)
		if err != nil {
			return err
		}
		a, err := f.accounts.CreateInternal(ctx, accountbiz.CreateInternalParams{
			TenantID: tenantID, LoginName: e.LoginName, LoginNameType: e.LoginNameType, PasswordHash: hash, Now: e.CreatedAt,
		})
		if err != nil {
			return err
		}
		item := *e
		item.AccountID = a.ID
		saved, err = f.repo.Save(ctx, tenantID, &item)
		return err
	})
	if err != nil {
		return nil, err
	}
	return saved, nil
}
