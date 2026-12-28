package data_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/data"
)

// createdAt 是测试里建系统角色、分配角色的时刻：写死成一个过去的时刻，带微秒。
var createdAt = time.Date(2026, 1, 1, 8, 30, 15, 123456000, time.UTC)

// stored 是从表 tenant_role 读回来的一行。列在这里另写一遍，不用仓储插入用的结构：那边写错了列，这里能查出来。
type stored struct {
	RoleID    uint64
	TenantID  uint64
	Type      int8
	Audience  int8
	AppID     uint64
	Code      string
	Name      string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// open 建好公共库、放三个租户，返回角色模块用的库。
func open(t *testing.T) *mdb.Manager {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return dbs
}

// inTx 开一个事务执行 fn，成功了就提交。
func inTx(t *testing.T, db *mdb.Manager, fn func(ctx context.Context) error) error {
	t.Helper()
	return idb.Public.Transaction(idb.Public.WithDB(t.Context(), db.MustDefault().DB()), fn)
}

// createAdmin 给租户 tenantID 建系统角色，返回它的 ID。
func createAdmin(t *testing.T, db *mdb.Manager, tenantID uint64) (id uint64) {
	t.Helper()
	require.NoError(t, inTx(t, db, func(ctx context.Context) (err error) {
		id, err = biz.NewRoleUsecase(data.NewRoleRepo()).CreateAdmin(ctx, tenantID, createdAt)
		return err
	}))
	return id
}

// createRole 给租户 tenantID 建一个编码是 code 的自定义角色，返回它的 ID。
func createRole(t *testing.T, db *mdb.Manager, tenantID uint64, code string) uint64 {
	t.Helper()
	ctx := idbtest.Context(t, tenantID)
	r, err := biz.NewRole(ctx, biz.CreateRoleParams{Code: code, Name: code}, createdAt)
	require.NoError(t, err)
	var saved *biz.Role
	err = idb.Public.Transaction(idb.Public.WithDB(ctx, db.MustDefault().DB()), func(ctx context.Context) error {
		var err error
		saved, err = data.NewRoleRepo().Save(ctx, r)
		return err
	})
	require.NoError(t, err)
	return saved.ID
}

// set 照调用方的写法，开一个事务、先加锁，再把账号的角色换成 roleIDs。
func set(t *testing.T, db *mdb.Manager, tenantID, accountID uint64, roleIDs ...uint64) error {
	t.Helper()
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	return inTx(t, db, func(ctx context.Context) error {
		if err := roles.LockAssignments(ctx, tenantID); err != nil {
			return err
		}
		return roles.SetAccountRoles(ctx, tenantID, accountID, roleIDs, createdAt)
	})
}

// assigned 返回租户 tenantID 的账号 accountID 分到的角色 ID，从小到大。
func assigned(t *testing.T, db *mdb.Manager, tenantID, accountID uint64) []uint64 {
	t.Helper()
	ids := []uint64{}
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Raw("SELECT role_id FROM tenant_account_role WHERE tenant_id = ? AND account_id = ? ORDER BY role_id",
		tenantID, accountID).Scan(&ids).Error)
	return ids
}

// isAdmin 在事务里调 IsAdmin。
func isAdmin(t *testing.T, db *mdb.Manager, tenantID, accountID uint64) (ok bool) {
	t.Helper()
	require.NoError(t, inTx(t, db, func(ctx context.Context) (err error) {
		ok, err = biz.NewRoleUsecase(data.NewRoleRepo()).IsAdmin(mtenant.WithID(ctx, strconv.FormatUint(tenantID, 10)), accountID)
		return err
	}))
	return ok
}

// load 从表里读角色 id 的那一行。
func load(t *testing.T, db *mdb.Manager, id uint64) stored {
	t.Helper()
	var row stored
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Table("tenant_role").Where("role_id = ?", id).Take(&row).Error)
	return row
}

// TestCreateAdmin 检查系统角色那一行每一列都对，一家只能建一个。
func TestCreateAdmin(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	db := open(t)
	var id uint64
	require.NoError(t, inTx(t, db, func(ctx context.Context) (err error) {
		// 存成 UTC、截到微秒
		id, err = roles.CreateAdmin(ctx, 1, createdAt.In(time.FixedZone("UTC+8", 8*60*60)).Add(789*time.Nanosecond))
		return err
	}))
	require.NotZero(t, id)

	row := load(t, db, id)
	assert.True(t, createdAt.Equal(row.CreatedAt), "created_at is %s, want %s", row.CreatedAt, createdAt)
	assert.True(t, createdAt.Equal(row.UpdatedAt), "updated_at is %s, want %s", row.UpdatedAt, createdAt)
	assert.Equal(t, stored{
		RoleID: id, TenantID: 1, Type: biz.TypeSystem, Audience: biz.AudienceInternal, Code: biz.CodeAdmin,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt, // 上面比过了，各种数据库读回来的时区不一样
	}, row)

	require.Error(t, inTx(t, db, func(ctx context.Context) error {
		_, err := roles.CreateAdmin(ctx, 1, createdAt)
		return err
	}), "one tenant has one admin role")
	assert.NotEqual(t, id, createAdmin(t, db, 2))
}

// TestSetAccountRoles 检查整体替换：重复的只算一次，空的表示清掉；不动别的账号。
func TestSetAccountRoles(t *testing.T) {
	db := open(t)
	admin := createAdmin(t, db, 1)
	clerk, sales := createRole(t, db, 1, "clerk"), createRole(t, db, 1, "sales")
	require.NoError(t, set(t, db, 1, 12, sales))

	require.NoError(t, set(t, db, 1, 11, sales, clerk, sales))
	assert.Equal(t, []uint64{clerk, sales}, assigned(t, db, 1, 11))
	require.NoError(t, set(t, db, 1, 11, admin))
	assert.Equal(t, []uint64{admin}, assigned(t, db, 1, 11), "the old roles are replaced")
	require.NoError(t, set(t, db, 1, 11, admin), "the same roles again")
	assert.Equal(t, []uint64{admin}, assigned(t, db, 1, 11))
	require.NoError(t, set(t, db, 1, 11))
	assert.Empty(t, assigned(t, db, 1, 11))
	assert.Equal(t, []uint64{sales}, assigned(t, db, 1, 12), "another account is not touched")
}

// TestSetAccountRolesNotFound 检查有一个不是本租户的内部角色时返回 ErrNotFound，原来的分配不变，提交了也不变。
func TestSetAccountRolesNotFound(t *testing.T) {
	db := open(t)
	createAdmin(t, db, 1)
	clerk, sales := createRole(t, db, 1, "clerk"), createRole(t, db, 1, "sales")
	other := createRole(t, db, 2, "clerk")
	require.NoError(t, inTx(t, db, func(ctx context.Context) error {
		tx, err := idb.Public.DB(ctx)
		if err != nil {
			return err
		}
		return tx.Exec("INSERT INTO tenant_role (tenant_id, type, audience, code, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			1, biz.TypeCustom, biz.AudienceExternal, "buyer", "Buyer", createdAt, createdAt).Error
	}))
	var external uint64
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Raw("SELECT role_id FROM tenant_role WHERE tenant_id = ? AND code = ?", 1, "buyer").Scan(&external).Error)
	require.NoError(t, set(t, db, 1, 11, clerk))

	for name, id := range map[string]uint64{"another tenant": other, "external": external, "no such id": external + 1000} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, inTx(t, db, func(ctx context.Context) error {
				err := biz.NewRoleUsecase(data.NewRoleRepo()).SetAccountRoles(ctx, 1, 11, []uint64{sales, id}, createdAt)
				assert.ErrorIs(t, err, biz.ErrNotFound)
				return nil // 提交：什么都没改
			}))
			assert.Equal(t, []uint64{clerk}, assigned(t, db, 1, 11))
		})
	}
}

// TestIsAdmin 检查分了系统角色才是管理员，只在自己那家是。
func TestIsAdmin(t *testing.T) {
	db := open(t)
	admin := createAdmin(t, db, 1)
	createAdmin(t, db, 2)
	clerk := createRole(t, db, 1, "clerk")
	require.NoError(t, set(t, db, 1, 11, admin, clerk))
	require.NoError(t, set(t, db, 1, 12, clerk))

	assert.True(t, isAdmin(t, db, 1, 11))
	assert.False(t, isAdmin(t, db, 1, 12), "a custom role does not make an admin")
	assert.False(t, isAdmin(t, db, 1, 13), "no roles")
	assert.False(t, isAdmin(t, db, 2, 11), "another tenant")
}

// TestRemoveAccount 检查只删这家这个账号的分配。
func TestRemoveAccount(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	db := open(t)
	admin := createAdmin(t, db, 1)
	clerk := createRole(t, db, 1, "clerk")
	require.NoError(t, set(t, db, 1, 11, admin, clerk))
	require.NoError(t, set(t, db, 1, 12, clerk))

	remove := func(tenantID, accountID uint64) {
		t.Helper()
		require.NoError(t, inTx(t, db, func(ctx context.Context) error {
			if err := roles.LockAssignments(ctx, tenantID); err != nil {
				return err
			}
			return roles.RemoveAccount(ctx, tenantID, accountID)
		}))
	}
	remove(2, 11)
	assert.Len(t, assigned(t, db, 1, 11), 2, "another tenant cannot remove them")
	remove(1, 11)
	remove(1, 11)
	assert.Empty(t, assigned(t, db, 1, 11))
	assert.Equal(t, []uint64{clerk}, assigned(t, db, 1, 12))
}

// TestLock 检查加锁不改任何东西；这家还没有系统角色时也不算错。
func TestLock(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	db := open(t)
	admin := createAdmin(t, db, 1)
	before := load(t, db, admin)
	require.NoError(t, inTx(t, db, func(ctx context.Context) error { return roles.LockAssignments(ctx, 1) }))
	require.NoError(t, inTx(t, db, func(ctx context.Context) error { return roles.LockAssignments(ctx, 2) }))
	assert.Equal(t, before, load(t, db, admin))
}

// TestRollback 检查这里的写操作都在调用方的事务里：事务回滚后什么都没留下。
func TestRollback(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	db := open(t)
	errAbort := errors.New("abort")
	var admin uint64
	err := inTx(t, db, func(ctx context.Context) (err error) {
		if admin, err = roles.CreateAdmin(ctx, 1, createdAt); err != nil {
			return err
		}
		if err := roles.SetAccountRoles(ctx, 1, 11, []uint64{admin}, createdAt); err != nil {
			return err
		}
		ok, err := roles.IsAdmin(mtenant.WithID(ctx, strconv.FormatUint(1, 10)), 11)
		if err != nil {
			return err
		}
		assert.True(t, ok, "seen inside the transaction")
		return errAbort
	})
	require.ErrorIs(t, err, errAbort)
	assert.Empty(t, assigned(t, db, 1, 11))
	var n int64
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Table("tenant_role").Count(&n).Error)
	assert.Zero(t, n)
}

// TestStorageErrors 检查库出错时（这里是表没了）返回库的错误：不当成找不到，IsAdmin 也不当成不是管理员。
func TestStorageErrors(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	db := open(t)
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Exec("DROP TABLE tenant_account_role").Error)
	require.NoError(t, db.MustDefault().DB().WithContext(t.Context()).Exec("DROP TABLE tenant_role").Error)

	for name, fn := range map[string]func(ctx context.Context) error{
		"Lock": func(ctx context.Context) error { return roles.LockAssignments(ctx, 1) },
		"CreateAdmin": func(ctx context.Context) error {
			_, err := roles.CreateAdmin(ctx, 1, createdAt)
			return err
		},
		"IsAdmin": func(ctx context.Context) error {
			_, err := roles.IsAdmin(mtenant.WithID(ctx, strconv.FormatUint(1, 10)), 11)
			return err
		},
		"SetAccountRoles": func(ctx context.Context) error {
			return roles.SetAccountRoles(ctx, 1, 11, []uint64{1}, createdAt)
		},
		"RemoveAccount": func(ctx context.Context) error {
			return roles.RemoveAccount(ctx, 1, 11)
		},
	} {
		err := inTx(t, db, fn)
		require.Error(t, err, name)
		assert.NotErrorIs(t, err, biz.ErrNotFound, name)
	}
}

// TestMissingDatabase 检查漏传公共库上下文时直接返回错误。
func TestMissingDatabase(t *testing.T) {
	roles := biz.NewRoleUsecase(data.NewRoleRepo())
	ctx := t.Context()
	require.ErrorIs(t, roles.LockAssignments(ctx, 1), mdb.ErrDatabaseNotFound)
	_, err := roles.CreateAdmin(ctx, 1, createdAt)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	_, err = roles.IsAdmin(mtenant.WithID(ctx, strconv.FormatUint(1, 10)), 1)
	require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, roles.SetAccountRoles(ctx, 1, 1, []uint64{1}, createdAt), mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, roles.RemoveAccount(ctx, 1, 1), mdb.ErrDatabaseNotFound)
}
