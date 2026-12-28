package data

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
)

// start 是测试里新建角色的时间，精确到微秒。
var start = time.Date(2026, 12, 26, 3, 0, 0, 123456000, time.UTC)

// newRepo 建一个公共库和两个业务库，放三个租户，返回连着公共库的仓储和库管理器。
func newRepo(t *testing.T) (biz.RoleRepo, *mdb.Manager) {
	t.Helper()
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	return NewRoleRepo(), dbs
}

// save 用工厂 biz.NewRole 造一个角色，存进 ctx 的租户，返回保存后的角色。
func save(t *testing.T, repo biz.RoleRepo, ctx context.Context, code, name string) *biz.Role {
	t.Helper()
	r, err := biz.NewRole(ctx, biz.CreateRoleParams{Code: code, Name: name}, start)
	require.NoError(t, err)
	saved, err := repo.Save(ctx, r)
	require.NoError(t, err)
	return saved
}

// admin 给租户 tenantID 建系统角色，返回它的 ID。
func admin(t *testing.T, base context.Context, tenantID uint64) (id uint64) {
	t.Helper()
	require.NoError(t, idb.Public.Transaction(base, func(ctx context.Context) (err error) {
		id, err = biz.NewRoleUsecase(NewRoleRepo()).CreateAdmin(ctx, tenantID, start)
		return err
	}))
	return id
}

// assign 把角色 roleIDs 分给租户 tenantID 的账号 accountID。
func assign(t *testing.T, base context.Context, tenantID, accountID uint64, roleIDs ...uint64) {
	t.Helper()
	roles := biz.NewRoleUsecase(NewRoleRepo())
	require.NoError(t, idb.Public.Transaction(base, func(ctx context.Context) error {
		if err := roles.LockAssignments(ctx, tenantID); err != nil {
			return err
		}
		return roles.SetAccountRoles(ctx, tenantID, accountID, roleIDs, start)
	}))
}

// TestRepo 在临时库上执行项目的实际迁移，验证表结构和仓储的增删改查。
func TestRepo(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")

		clerk := save(t, repo, ctx, "clerk", "店员")
		require.NotZero(t, clerk.ID)
		assert.Equal(t, &biz.Role{ID: clerk.ID, Type: biz.TypeCustom, Code: "clerk", Name: "店员", CreatedAt: start, UpdatedAt: start}, clerk)
		sales := save(t, repo, ctx, "sales", "Sales")
		adminID := admin(t, base, 1)

		got, err := repo.FindByID(ctx, clerk.ID)
		require.NoError(t, err)
		assert.Equal(t, clerk, got, "the row reads back as saved, times are UTC with microseconds")

		system := &biz.Role{ID: adminID, Type: biz.TypeSystem, Code: biz.CodeAdmin, CreatedAt: start, UpdatedAt: start}
		roles, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Equal(t, []*biz.Role{system, clerk, sales}, roles, "the system role comes first, its name is not stored")

		duplicate, err := biz.NewRole(ctx, biz.CreateRoleParams{Code: "clerk", Name: "Again"}, start)
		require.NoError(t, err)
		_, err = repo.Save(ctx, duplicate)
		require.ErrorIs(t, err, biz.ErrCodeTaken)

		later := start.Add(time.Hour)
		change := &biz.Role{ID: clerk.ID, Type: biz.TypeCustom, Code: "cashier", Name: "收银", UpdatedAt: later}
		want := &biz.Role{ID: clerk.ID, Type: biz.TypeCustom, Code: "cashier", Name: "收银", CreatedAt: start, UpdatedAt: later}
		for _, name := range []string{"update", "the same update again"} {
			updated, err := repo.Update(ctx, change)
			require.NoError(t, err, name)
			assert.Equal(t, want, updated, "%s: created_at is kept", name)
		}
		_, err = repo.Update(ctx, &biz.Role{ID: clerk.ID, Code: "sales", Name: "收银", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrCodeTaken)
		_, err = repo.Update(ctx, &biz.Role{ID: sales.ID + 100, Code: "none", Name: "None", UpdatedAt: later})
		require.ErrorIs(t, err, biz.ErrNotFound)
		got, err = repo.FindByID(ctx, sales.ID)
		require.NoError(t, err)
		assert.Equal(t, sales, got, "other roles are not changed")

		require.NoError(t, repo.Delete(ctx, clerk.ID))
		_, err = repo.FindByID(ctx, clerk.ID)
		require.ErrorIs(t, err, biz.ErrNotFound)
		require.ErrorIs(t, repo.Delete(ctx, clerk.ID), biz.ErrNotFound)
		save(t, repo, ctx, "cashier", "the code can be used again")
	})
}

// TestAccounts 检查查账号的角色、是不是管理员，以及分着的角色删不掉。
func TestAccounts(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		clerk := save(t, repo, ctx, "clerk", "店员")
		sales := save(t, repo, ctx, "sales", "销售")
		adminID := admin(t, base, 1)
		assign(t, base, 1, 11, sales.ID, adminID)
		assign(t, base, 1, 12, sales.ID, clerk.ID)

		for id, want := range map[uint64]bool{11: true, 12: false, 13: false} {
			got, err := repo.IsAdmin(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, want, got, "account %d", id)
		}

		byAccount, err := repo.ListByAccounts(ctx, []uint64{11, 12, 13})
		require.NoError(t, err)
		system := &biz.Role{ID: adminID, Type: biz.TypeSystem, Code: biz.CodeAdmin, CreatedAt: start, UpdatedAt: start}
		assert.Equal(t, map[uint64][]*biz.Role{11: {system, sales}, 12: {clerk, sales}}, byAccount)
		assert.NotSame(t, byAccount[11][1], byAccount[12][1], "accounts do not share a role object")

		byAccount, err = repo.ListByAccounts(ctx, []uint64{13})
		require.NoError(t, err)
		assert.Empty(t, byAccount)
		byAccount, err = repo.ListByAccounts(ctx, nil)
		require.NoError(t, err)
		assert.Empty(t, byAccount)

		require.ErrorIs(t, repo.Delete(ctx, clerk.ID), biz.ErrInUse)
		_, err = repo.FindByID(ctx, clerk.ID)
		require.NoError(t, err)
		assign(t, base, 1, 12, sales.ID)
		require.NoError(t, repo.Delete(ctx, clerk.ID))
	})
}

// TestTenantIsolation 检查 1 号租户的角色和分配，2 号、3 号看不到、改不了、删不掉。
func TestTenantIsolation(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx1 := mtenant.WithID(base, "1")
		mine := save(t, repo, ctx1, "clerk", "店员")
		adminID := admin(t, base, 1)
		assign(t, base, 1, 11, adminID, mine.ID)

		for _, id := range []uint64{2, 3} {
			ctx := mtenant.WithID(base, strconv.FormatUint(id, 10))
			_, err := repo.FindByID(ctx, mine.ID)
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d reads", id)
			_, err = repo.Update(ctx, &biz.Role{ID: mine.ID, Code: "stolen", Name: "Stolen", UpdatedAt: start.Add(time.Hour)})
			assert.ErrorIs(t, err, biz.ErrNotFound, "tenant %d updates", id)
			assert.ErrorIs(t, repo.Delete(ctx, mine.ID), biz.ErrNotFound, "tenant %d deletes", id)

			roles, err := repo.List(ctx)
			require.NoError(t, err)
			assert.Empty(t, roles, "tenant %d lists", id)
			ok, err := repo.IsAdmin(ctx, 11)
			require.NoError(t, err)
			assert.False(t, ok, "account 11 is not an admin of tenant %d", id)
			byAccount, err := repo.ListByAccounts(ctx, []uint64{11})
			require.NoError(t, err)
			assert.Empty(t, byAccount, "tenant %d lists the roles of another tenant's account", id)

			save(t, repo, ctx, "clerk", "the same code in another tenant")
		}

		got, err := repo.FindByID(ctx1, mine.ID)
		require.NoError(t, err)
		assert.Equal(t, mine, got, "the role is untouched")
	})
}

// TestExternalRoles 检查外部角色不归本模块管：看不到、删不掉，编码也不和内部角色冲突。
func TestExternalRoles(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		db, err := idb.Public.DB(base)
		require.NoError(t, err)
		require.NoError(t, db.Exec("INSERT INTO tenant_role (tenant_id, type, audience, code, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
			1, biz.TypeCustom, biz.AudienceExternal, "buyer", "Buyer", start, start).Error)
		var id uint64
		require.NoError(t, db.Raw("SELECT role_id FROM tenant_role WHERE tenant_id = ? AND code = ?", 1, "buyer").Scan(&id).Error)

		roles, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Empty(t, roles)
		_, err = repo.FindByID(ctx, id)
		require.ErrorIs(t, err, biz.ErrNotFound)
		require.ErrorIs(t, repo.Delete(ctx, id), biz.ErrNotFound)
		save(t, repo, ctx, "buyer", "an internal role with the same code")
	})
}

// TestWriteError 检查写失败后复查编码：被占了返回 ErrCodeTaken（别人抢先用了它），没被占返回原来的错误。
func TestWriteError(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx := mtenant.WithID(base, "1")
		clerk := save(t, repo, ctx, "clerk", "店员")
		failed := errors.New("duplicate key")
		uc := biz.NewRoleUsecase(repo)
		check := func(code string, exceptID uint64) error {
			err := idb.Public.Transaction(ctx, func(txCtx context.Context) error {
				db, err := idb.Public.DB(txCtx)
				require.NoError(t, err)
				// 事务里能看到的临时角色，回滚后不能再导致冲突。
				save(t, repo, txCtx, "sales", "销售")
				return writeError(db, failed)
			})
			require.ErrorIs(t, err, failed)
			require.ErrorIs(t, err, biz.ErrRoleWrite)
			return uc.ResolveWriteError(ctx, err, code, exceptID)
		}
		assert.ErrorIs(t, uc.ResolveWriteError(ctx, failed, "clerk", 0), failed)
		assert.ErrorIs(t, check("clerk", 0), biz.ErrCodeTaken)
		assert.ErrorIs(t, check("clerk", clerk.ID), failed, "the code is its own")
		assert.ErrorIs(t, check("sales", 0), failed)
	})
}

// TestUnknownTenant 检查认不出租户时什么都不做，返回 idb.ErrUnknownTenant。
func TestUnknownTenant(t *testing.T) {
	repo, dbs := newRepo(t)
	idbtest.Public(t, dbs, func(base context.Context) {
		ctx := base
		role := &biz.Role{Type: biz.TypeCustom, Code: "clerk", Name: "店员", CreatedAt: start, UpdatedAt: start}

		for name, call := range map[string]func() error{
			"Save":           func() error { _, err := repo.Save(ctx, role); return err },
			"Update":         func() error { _, err := repo.Update(ctx, role); return err },
			"FindByID":       func() error { _, err := repo.FindByID(ctx, 1); return err },
			"List":           func() error { _, err := repo.List(ctx); return err },
			"Delete":         func() error { return repo.Delete(ctx, 1) },
			"IsAdmin":        func() error { _, err := repo.IsAdmin(ctx, 1); return err },
			"ListByAccounts": func() error { _, err := repo.ListByAccounts(ctx, []uint64{1}); return err },
		} {
			assert.ErrorIs(t, call(), idb.ErrUnknownTenant, name)
		}
	})
}
