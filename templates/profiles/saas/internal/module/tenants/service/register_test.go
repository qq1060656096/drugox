package service

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/isequence"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	employeesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	employeesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/data"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	rolesdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/data"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz/biztest"
	verificationdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/data"
)

// errStorage 是 failCreate 让插入返回的错误，模拟数据库故障。
var errStorage = errors.New("storage unavailable")

var at = time.Date(2026, 12, 24, 5, 6, 7, 123456000, time.UTC)

// verifiedRegistration 保存已经完成校验的注册资料和对应的验证码 ID。
type verifiedRegistration struct {
	*biz.Registration
	CodeID uint64
}

type registerTest struct {
	db  *gorm.DB
	dbs *mdb.Manager
	svc *RegisterService
}

func newRegisterTest(t *testing.T) *registerTest {
	t.Helper()
	dbs, db := idbtest.Open(t)
	cfg := func(name, host string, port int) bool {
		return (name == "shop_biz_01" || name == "shop_biz_02") && host == "" && port == 0
	}
	d, err := biz.NewDatabase(t.Context(), biz.AddDatabaseParams{Name: "shop_biz_01", AcceptNewTenant: true}, at)
	require.NoError(t, err)
	ctx := idb.Public.WithDB(t.Context(), dbs.MustDefault().DB())
	_, err = data.NewDatabaseRepo().Save(ctx, d)
	require.NoError(t, err)
	svc := NewRegisterService(
		biz.NewRegisterUsecase(data.NewRegisterRepo(cfg), "Asia/Shanghai", biz.WithClock(func() time.Time { return at.Add(time.Minute) })),
		verificationbiz.NewCodeUsecase(verificationdata.NewCodeRepo(), &biztest.Sender{}),
		accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()),
		rolesbiz.NewRoleUsecase(rolesdata.NewRoleRepo()),
		employeesbiz.NewEmployeeUsecase(employeesdata.NewEmployeeRepo()),
	)
	return &registerTest{db: db, dbs: dbs, svc: svc}
}

func insertExisting(t *testing.T, db *gorm.DB, code string) {
	t.Helper()
	require.NoError(t, db.Exec("INSERT INTO tenant (tenant_code, name, status, time_zone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
		code, "Shop "+code, biz.StatusEnabled, "Asia/Shanghai", at, at).Error)
}

// register 从核验完成的步骤开始，验证多模块写入的事务边界。
func (rt *registerTest) register(t *testing.T, reg *verifiedRegistration) (*biz.Tenant, error) {
	t.Helper()
	return rt.svc.register(idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB()), reg.Registration, reg.CodeID)
}

// registration 给手机号 mobile 存一条注册用的验证码，返回用它注册的内容；tenantCode 是自己填的编号，空串由系统领。
func (rt *registerTest) registration(t *testing.T, mobile, tenantCode string) *verifiedRegistration {
	t.Helper()
	c, _, err := verificationbiz.NewCode(t.Context(), verificationbiz.SendCodeParams{Mobile: mobile, Purpose: int(verificationbiz.PurposeRegister)}, at)
	require.NoError(t, err)
	// 忘掉这个号上次是什么时候发的：同一个号可以连着存，不用隔够时间
	require.NoError(t, rt.db.Exec("DELETE FROM verification_contact WHERE contact = ?", mobile).Error)
	err = idb.Public.Transaction(idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB()), func(ctx context.Context) error {
		var err error
		c, err = verificationdata.NewCodeRepo().Save(ctx, c, verificationbiz.SendInterval)
		return err
	})
	require.NoError(t, err)
	return &verifiedRegistration{CodeID: c.ID, Registration: &biz.Registration{
		Mobile: mobile, TenantName: "Shop " + mobile, Name: "Owner " + mobile, TenantCode: tenantCode,
		PasswordHash: "hash of " + mobile, TimeZone: "Asia/Shanghai", Now: at.Add(time.Minute),
	}}
}

// state 是注册会动到的东西现在的样子。
type state struct {
	UsedCodes    int64  // 用掉的验证码有几条
	LastTenant   uint64 // 租户编号发到几了
	Sequences    int64  // 号段有几个，每家租户的账号编号各一个
	Tenants      int64
	Accounts     int64
	Roles        int64
	AccountRoles int64 // 角色分配有几条
	Employees    int64
}

// state 查出现在的 state。
func (rt *registerTest) state(t *testing.T) state {
	t.Helper()
	var s state
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM verification_code WHERE used_at IS NOT NULL").Scan(&s.UsedCodes).Error)
	require.NoError(t, rt.db.Raw("SELECT current_value FROM sequence WHERE tenant_id = 0 AND name = ?", isequence.TenantCode).Scan(&s.LastTenant).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM sequence").Scan(&s.Sequences).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM tenant").Scan(&s.Tenants).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM tenant_account").Scan(&s.Accounts).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM tenant_role").Scan(&s.Roles).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM tenant_account_role").Scan(&s.AccountRoles).Error)
	require.NoError(t, rt.db.Raw("SELECT COUNT(*) FROM tenant_employee").Scan(&s.Employees).Error)
	return s
}

// failCreate 让之后往表 table 的插入都返回 errStorage。
func (rt *registerTest) failCreate(t *testing.T, table string) {
	t.Helper()
	require.NoError(t, rt.db.Callback().Create().Before("gorm:create").Register("test:fail_create", func(tx *gorm.DB) {
		if tx.Statement.Table == table {
			_ = tx.AddError(errStorage)
		}
	}))
}

// hideDuplicates 让事务里的 taken 什么都查不到，和别人刚插入、还没提交时一样：这样插入才会真的撞上唯一键。
// 事务外的查询不受影响。
func (rt *registerTest) hideDuplicates(t *testing.T) {
	t.Helper()
	require.NoError(t, rt.db.Callback().Query().After("gorm:query").Register("test:hide_duplicates", func(tx *gorm.DB) {
		n, isCount := tx.Statement.Dest.(*int64)
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); inTx && isCount {
			*n = 0
		}
	}))
}

// TestRegistrationDBLimit 检查两次数据库操作在同一处排队，取消时不能开始事务或核验。
func TestRegistrationDBLimit(t *testing.T) {
	rt := newRegisterTest(t)
	WithRegistrationDBLimit(1)(rt.svc)
	reg := rt.registration(t, "13800000001", "")
	release, err := rt.svc.dbSlots.Acquire(t.Context())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = rt.svc.checkCode(ctx, reg.Mobile, "000000")
	require.ErrorIs(t, err, context.Canceled)
	_, err = rt.svc.register(ctx, reg.Registration, reg.CodeID)
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, rt.svc.dbSlots, 1)
	release()
	// 模拟在取连接前记录了较早的时间。真正消费验证码和创建租户用同一事务开始时的时间。
	reg.Now = at
	tenant, err := rt.register(t, reg)
	require.NoError(t, err)
	require.Equal(t, at.Add(time.Minute), tenant.CreatedAt)
	require.Empty(t, rt.svc.dbSlots)
}

// TestRegister 检查注册成功后各张表里的内容：租户分到了业务库，有第一个账号，这个账号分了系统角色、有员工资料，
// 验证码用掉了；系统发的编号从 GS000001 开始。
func TestRegister(t *testing.T) {
	rt := newRegisterTest(t)
	reg := rt.registration(t, "13800000001", "")
	tenant, err := rt.register(t, reg)
	require.NoError(t, err)

	want := &biz.Tenant{ID: tenant.ID, Code: "GS000001", Name: "Shop 13800000001", Status: biz.StatusEnabled, TimeZone: "Asia/Shanghai", CreatedAt: reg.Now, UpdatedAt: reg.Now}
	assert.Equal(t, want, tenant)
	stored := rt.findByCode(t, "GS000001")
	assert.Equal(t, want, stored)
	var row struct {
		RegistrantContact string
		DBName            string `gorm:"column:db_name"`
		IsTest            int8
	}
	require.NoError(t, rt.db.Raw("SELECT registrant_contact, db_name, is_test FROM tenant WHERE tenant_id = ?", tenant.ID).Scan(&row).Error)
	assert.Equal(t, "13800000001", row.RegistrantContact)
	assert.Equal(t, "shop_biz_01", row.DBName)
	assert.Zero(t, row.IsTest)

	var account struct {
		TenantID            uint64
		AccountType         int8
		LoginName           string
		LoginNameType       int8
		Code                string
		PasswordHash        string
		VerifiedContactType int8
		VerifiedContact     string
		CreatedAt           time.Time
	}
	require.NoError(t, rt.db.Raw("SELECT tenant_id, account_type, login_name, login_name_type, code, password_hash, verified_contact_type, verified_contact, created_at FROM tenant_account").Scan(&account).Error)
	assert.Equal(t, tenant.ID, account.TenantID)
	assert.EqualValues(t, 1, account.AccountType, "internal")
	assert.Equal(t, "13800000001", account.LoginName)
	assert.Equal(t, accountbiz.LoginNameMobile, account.LoginNameType)
	assert.Equal(t, "00000001", account.Code)
	assert.Equal(t, reg.PasswordHash, account.PasswordHash)
	assert.Equal(t, icontact.Mobile, account.VerifiedContactType)
	assert.Equal(t, "13800000001", account.VerifiedContact)
	assert.WithinDuration(t, reg.Now, account.CreatedAt, 0)

	var usedAt time.Time
	require.NoError(t, rt.db.Raw("SELECT used_at FROM verification_code WHERE verification_code_id = ?", reg.CodeID).Scan(&usedAt).Error)
	assert.WithinDuration(t, reg.Now, usedAt, 0)
	assert.Equal(t, state{UsedCodes: 1, LastTenant: 1, Sequences: 2, Tenants: 1, Accounts: 1, Roles: 1, AccountRoles: 1, Employees: 1}, rt.state(t))
	rt.assertAdmin(t, tenant.ID, reg)

	// 自己填编号的不领号，下一家还是接着发
	tenant, err = rt.register(t, rt.registration(t, "13800000002", "ACME"))
	require.NoError(t, err)
	assert.Equal(t, "ACME", tenant.Code)
	tenant, err = rt.register(t, rt.registration(t, "13800000003", ""))
	require.NoError(t, err)
	assert.Equal(t, "GS000002", tenant.Code)
}

// assertAdmin 检查租户 tenantID 的第一个账号按 reg 成了管理员：有系统角色 admin，分给了这个账号，账号有员工资料。
// 库里这时要只有这一家注册的租户。
func (rt *registerTest) assertAdmin(t *testing.T, tenantID uint64, reg *verifiedRegistration) {
	t.Helper()
	var accountID uint64
	require.NoError(t, rt.db.Raw("SELECT account_id FROM tenant_account WHERE tenant_id = ?", tenantID).Scan(&accountID).Error)

	// 可以为空的列用 sql.NullString 读：Oracle 把空串存成 NULL
	var role struct {
		RoleID    uint64
		TenantID  uint64
		Type      int8
		Audience  int8
		AppID     uint64
		Code      string
		Name      sql.NullString
		CreatedAt time.Time
	}
	require.NoError(t, rt.db.Raw("SELECT role_id, tenant_id, type, audience, app_id, code, name, created_at FROM tenant_role").Scan(&role).Error)
	assert.Equal(t, tenantID, role.TenantID)
	assert.Equal(t, rolesbiz.TypeSystem, role.Type)
	assert.Equal(t, rolesbiz.AudienceInternal, role.Audience)
	assert.Zero(t, role.AppID)
	assert.Equal(t, rolesbiz.CodeAdmin, role.Code)
	assert.Empty(t, role.Name.String, "the name of a system role is not stored")
	assert.WithinDuration(t, reg.Now, role.CreatedAt, 0)

	var assigned struct {
		TenantID  uint64
		AccountID uint64
		RoleID    uint64
		CreatedAt time.Time
	}
	require.NoError(t, rt.db.Raw("SELECT tenant_id, account_id, role_id, created_at FROM tenant_account_role").Scan(&assigned).Error)
	assert.Equal(t, tenantID, assigned.TenantID)
	assert.Equal(t, accountID, assigned.AccountID)
	assert.Equal(t, role.RoleID, assigned.RoleID)
	assert.WithinDuration(t, reg.Now, assigned.CreatedAt, 0)

	var employee struct {
		TenantID  uint64
		AccountID uint64
		Name      string
		Mobile    sql.NullString
		Email     sql.NullString
		Position  sql.NullString
		IsDel     int8
		CreatedAt time.Time
		UpdatedAt time.Time
	}
	require.NoError(t, rt.db.Raw("SELECT tenant_id, account_id, name, mobile, email, position, is_del, created_at, updated_at FROM tenant_employee").Scan(&employee).Error)
	assert.Equal(t, tenantID, employee.TenantID)
	assert.Equal(t, accountID, employee.AccountID)
	assert.Equal(t, reg.Name, employee.Name)
	assert.Equal(t, reg.Mobile, employee.Mobile.String)
	assert.Empty(t, employee.Email.String)
	assert.Empty(t, employee.Position.String)
	assert.Zero(t, employee.IsDel)
	assert.WithinDuration(t, reg.Now, employee.CreatedAt, 0)
	assert.WithinDuration(t, reg.Now, employee.UpdatedAt, 0)
}

// TestRegisterRollback 检查每一步失败后什么都没留下：验证码没用掉，编号没发出去，租户、账号、号段、角色、员工都没多。
func TestRegisterRollback(t *testing.T) {
	const mobile = "13800000001"
	for _, tt := range []struct {
		name    string
		code    string // 自己填的编号
		prepare func(t *testing.T, rt *registerTest, reg *verifiedRegistration)
		want    error
	}{
		{"code used", "", func(t *testing.T, rt *registerTest, reg *verifiedRegistration) {
			require.NoError(t, rt.db.Exec("UPDATE verification_code SET used_at = ? WHERE verification_code_id = ?", at, reg.CodeID).Error)
		}, verificationbiz.ErrInvalidCode},
		{"no database accepts new tenants", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			require.NoError(t, rt.db.Exec("UPDATE business_database SET accept_new_tenant = 0").Error)
		}, biz.ErrNoDatabase},
		{"contact registered", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			insertExisting(t, rt.db, "OTHER")
			require.NoError(t, rt.db.Exec("UPDATE tenant SET registrant_contact = ?", mobile).Error)
		}, biz.ErrContactRegistered},
		{"tenant code taken", "ACME", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			insertExisting(t, rt.db, "ACME")
		}, biz.ErrCodeTaken},
		{"no tenant code sequence", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			require.NoError(t, rt.db.Exec("DELETE FROM sequence").Error)
		}, isequence.ErrNotDefined},
		{"creating the tenant fails", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			rt.failCreate(t, "tenant")
		}, errStorage},
		{"creating the account fails", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			rt.failCreate(t, "tenant_account")
		}, errStorage},
		{"creating the admin role fails", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			rt.failCreate(t, "tenant_role")
		}, errStorage},
		{"assigning the admin role fails", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			rt.failCreate(t, "tenant_account_role")
		}, errStorage},
		{"creating the employee fails", "", func(t *testing.T, rt *registerTest, _ *verifiedRegistration) {
			rt.failCreate(t, "tenant_employee")
		}, errStorage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRegisterTest(t)
			reg := rt.registration(t, mobile, tt.code)
			tt.prepare(t, rt, reg)
			before := rt.state(t)
			tenant, err := rt.register(t, reg)
			assert.Nil(t, tenant)
			require.ErrorIs(t, err, tt.want)
			assert.Equal(t, before, rt.state(t))
		})
	}
}

// TestRegisterRetry 检查失败的那次把验证码和编号都退回来了：问题解决后用同一条验证码再注册能成功，领到的还是第一个编号。
func TestRegisterRetry(t *testing.T) {
	rt := newRegisterTest(t)
	reg := rt.registration(t, "13800000001", "")
	require.NoError(t, rt.db.Exec("UPDATE business_database SET accept_new_tenant = 0").Error)
	_, err := rt.register(t, reg)
	require.ErrorIs(t, err, biz.ErrNoDatabase)

	require.NoError(t, rt.db.Exec("UPDATE business_database SET accept_new_tenant = 1").Error)
	tenant, err := rt.register(t, reg)
	require.NoError(t, err)
	assert.Equal(t, "GS000001", tenant.Code)
}

// TestRegisterDuplicate 检查事务里没查出来、插入才撞上唯一键时：回滚后查出是号还是编号被占了；
// 撞的是系统发的编号，不是用户的问题，返回原来的错误。每种情况都什么都没留下。
func TestRegisterDuplicate(t *testing.T) {
	const mobile = "13800000001"
	for _, tt := range []struct {
		name     string
		existing string // 已有的租户的编号
		contact  any    // 已有的租户的注册人
		code     string // 自己填的编号
		want     error  // nil 表示要原来的错误
	}{
		{"contact", "OTHER", mobile, "", biz.ErrContactRegistered},
		{"tenant code", "ACME", nil, "ACME", biz.ErrCodeTaken},
		{"both", "ACME", mobile, "ACME", biz.ErrContactRegistered},
		{"assigned tenant code", "GS000001", nil, "", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRegisterTest(t)
			reg := rt.registration(t, mobile, tt.code)
			insertExisting(t, rt.db, tt.existing)
			if tt.contact != nil {
				require.NoError(t, rt.db.Exec("UPDATE tenant SET registrant_contact = ?", tt.contact).Error)
			}
			before := rt.state(t)
			rt.hideDuplicates(t)

			_, err := rt.register(t, reg)
			if tt.want != nil {
				require.Equal(t, tt.want, err)
			} else {
				require.ErrorContains(t, err, "tenants: create tenant: ")
				assert.NotErrorIs(t, err, biz.ErrContactRegistered)
				assert.NotErrorIs(t, err, biz.ErrCodeTaken)
			}
			assert.Equal(t, before, rt.state(t))
		})
	}
}

// TestRegisterDuplicateNotLogged 检查插入撞上唯一键时 SQL 日志里什么都没有：不然那条插入的 SQL、
// 数据库报的错（如 MySQL 的 Duplicate entry）会把手机号带进日志。
func TestRegisterDuplicateNotLogged(t *testing.T) {
	const mobile = "13800000001"
	rt := newRegisterTest(t)
	reg := rt.registration(t, mobile, "ACME")
	insertExisting(t, rt.db, "ACME")
	var log bytes.Buffer
	rt.db.Logger = logger.NewSlogLogger(
		slog.New(slog.NewTextHandler(&log, nil)), logger.Config{LogLevel: logger.Warn})
	rt.hideDuplicates(t)

	_, err := rt.register(t, reg)
	require.Equal(t, biz.ErrCodeTaken, err)
	require.NoError(t, rt.db.Exec("UPDATE tenant SET registrant_contact = ?", mobile).Error)
	_, err = rt.register(t, reg)
	require.Equal(t, biz.ErrContactRegistered, err)
	assert.Empty(t, log.String())
}

// TestRegisterDuplicateLookupFails 检查插入撞上唯一键、回滚后又查不了库时，返回的是查库的错误，不是插入的错误：
// 插入的错误里可能带着手机号，会跟着进日志。
func TestRegisterDuplicateLookupFails(t *testing.T) {
	const mobile = "13800000001"
	rt := newRegisterTest(t)
	reg := rt.registration(t, mobile, "")
	insertExisting(t, rt.db, "OTHER")
	require.NoError(t, rt.db.Exec("UPDATE tenant SET registrant_contact = ?", mobile).Error)
	rt.hideDuplicates(t)
	require.NoError(t, rt.db.Callback().Query().Before("gorm:query").Register("test:fail_lookup", func(tx *gorm.DB) {
		if _, inTx := tx.Statement.ConnPool.(gorm.TxCommitter); !inTx {
			_ = tx.AddError(errStorage)
		}
	}))

	tenant, err := rt.register(t, reg)
	assert.Nil(t, tenant)
	require.ErrorIs(t, err, errStorage)
	assert.NotContains(t, err.Error(), mobile)
}

// TestRegisterSimilarCodes 检查自己填的编号带横线、和系统发的只差横线时，各算各的：系统照样发得出号，按编号也只查到自己那家。
// 哪些字符算相同由库的排序规则决定，有的规则比较时几乎不看横线，所以要连着库测。
func TestRegisterSimilarCodes(t *testing.T) {
	rt := newRegisterTest(t)
	want := make(map[string]uint64) // 编号对应的租户 ID
	for i, code := range []string{"GS-000001", "GS000001-", "-GS000001", "GS00000-1", "GS000001A", "GS00000L", "GSO00001", ""} {
		reg := rt.registration(t, fmt.Sprintf("1380000%04d", i), code)
		tenant, err := rt.register(t, reg)
		require.NoError(t, err, "%q", code)
		want[tenant.Code] = tenant.ID
	}
	require.Contains(t, want, "GS000001", "the system still assigns its own code")
	require.Len(t, want, 8)
	for code, id := range want {
		got := rt.findByCode(t, code)
		assert.Equal(t, id, got.ID, code)
	}
}

func (rt *registerTest) findByCode(t *testing.T, code string) *biz.Tenant {
	t.Helper()
	ctx := idb.Public.WithDB(t.Context(), rt.dbs.MustDefault().DB())
	got, err := data.NewTenantRepo().FindByCode(ctx, code)
	require.NoError(t, err, code)
	return got
}

// registerAll 同时注册 regs，返回各自的租户和错误，下标和 regs 对应。
func (rt *registerTest) registerAll(t *testing.T, regs []*verifiedRegistration) ([]*biz.Tenant, []error) {
	t.Helper()
	tenants, errs := make([]*biz.Tenant, len(regs)), make([]error, len(regs))
	var wg sync.WaitGroup
	for i, reg := range regs {
		wg.Go(func() { tenants[i], errs[i] = rt.register(t, reg) })
	}
	wg.Wait()
	return tenants, errs
}

// TestRegisterSameContactConcurrently 检查同一个号同时注册两次只有一个成功：
// 拿同一条验证码的，另一个是验证码不对；各拿一条的，另一个是号注册过了。
func TestRegisterSameContactConcurrently(t *testing.T) {
	for _, tt := range []struct {
		name     string
		sameCode bool
		want     error
	}{
		{"same verification code", true, verificationbiz.ErrInvalidCode},
		{"two verification codes", false, biz.ErrContactRegistered},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRegisterTest(t)
			regs := []*verifiedRegistration{rt.registration(t, "13800000001", ""), rt.registration(t, "13800000001", "")}
			if tt.sameCode {
				regs[1].CodeID = regs[0].CodeID
			}
			_, errs := rt.registerAll(t, regs)
			if errs[0] != nil {
				errs[0], errs[1] = errs[1], errs[0]
			}
			require.NoError(t, errs[0], "one of them succeeds")
			require.ErrorIs(t, errs[1], tt.want)
			assert.Equal(t, state{UsedCodes: 1, LastTenant: 1, Sequences: 2, Tenants: 1, Accounts: 1, Roles: 1, AccountRoles: 1, Employees: 1}, rt.state(t))
		})
	}
}

// TestRegisterConcurrently 检查 10 个不同的号同时注册都成功，每家都有自己的第一个账号、管理员角色和员工资料：
// 系统发的编号是 GS000001 往后，一个不重、一个不漏；自己填编号的不在 tenant_code 那一行排队，也不能互相等成死锁。
func TestRegisterConcurrently(t *testing.T) {
	const n = 10
	for _, tt := range []struct {
		name string
		own  func(i int) bool // 第 i 个自己填编号
	}{
		{"assigned codes", func(int) bool { return false }},
		{"own codes", func(int) bool { return true }},
		{"both", func(i int) bool { return i%2 == 0 }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rt := newRegisterTest(t)
			var (
				regs     []*verifiedRegistration
				want     []string
				assigned int
			)
			for i := range n {
				code := ""
				if tt.own(i) {
					code = fmt.Sprintf("SHOP%02d", i)
					want = append(want, code)
				} else {
					assigned++
					want = append(want, fmt.Sprintf("GS%06d", assigned))
				}
				regs = append(regs, rt.registration(t, fmt.Sprintf("138000000%02d", i), code))
			}
			tenants, errs := rt.registerAll(t, regs)
			var got []string
			for i := range n {
				require.NoError(t, errs[i])
				got = append(got, tenants[i].Code)
			}
			assert.ElementsMatch(t, want, got)
			assert.Equal(t, state{
				UsedCodes: n, LastTenant: uint64(assigned), Sequences: n + 1,
				Tenants: n, Accounts: n, Roles: n, AccountRoles: n, Employees: n,
			}, rt.state(t))
			var codes []string
			require.NoError(t, rt.db.Raw("SELECT DISTINCT code FROM tenant_account").Scan(&codes).Error)
			assert.Equal(t, []string{"00000001"}, codes, "each tenant counts its own accounts")
		})
	}
}
