package data

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// newDatabase 用工厂 biz.NewDatabase 造一个还没登记的业务库，登记时间是 at，和正式代码里交给 Save 的一样。
func newDatabase(t *testing.T, name string, accept bool) *biz.Database {
	t.Helper()
	d, err := biz.NewDatabase(t.Context(), biz.AddDatabaseParams{Name: name, AcceptNewTenant: accept}, at)
	require.NoError(t, err)
	return d
}

// assertDatabase 检查业务库 got 的名字、收不收新租户、租户有几家和两个时间。
func assertDatabase(t *testing.T, got *biz.Database, name string, accept bool, tenants int64, updatedAt time.Time) {
	t.Helper()
	require.NotNil(t, got)
	assert.Equal(t, name, got.Name)
	assert.Equal(t, accept, got.AcceptNewTenant, "accept_new_tenant of %s", name)
	assert.Equal(t, tenants, got.TenantCount, "tenants in %s", name)
	assert.WithinDuration(t, at, got.CreatedAt, 0, "created_at of %s", name)
	assert.WithinDuration(t, updatedAt, got.UpdatedAt, 0, "updated_at of %s", name)
}

// TestDatabaseRepo 在临时库上执行项目的实际迁移，检查登记、重复登记、开关收新租户和列表，租户按 db_name 数。
func TestDatabaseRepo(t *testing.T) {
	dbs, _ := plain.Open(t)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		repo := NewDatabaseRepo()

		items, err := repo.List(ctx)
		require.NoError(t, err)
		assert.Empty(t, items, "nothing is registered by the migrations")

		insertTenant(t, db, tenantRow("GS000001"), "shop_biz_01")
		stopped := tenantRow("GS000002")
		stopped.Status = biz.StatusDisabled
		insertTenant(t, db, stopped, "shop_biz_01")
		insertTenant(t, db, tenantRow("GS000003"), nil) // 还没分业务库，哪个库都不算

		d, err := repo.Save(ctx, newDatabase(t, "shop_biz_02", true))
		require.NoError(t, err)
		assertDatabase(t, d, "shop_biz_02", true, 0, at)
		d, err = repo.Save(ctx, newDatabase(t, "shop_biz_01", false))
		require.NoError(t, err)
		assertDatabase(t, d, "shop_biz_01", false, 2, at)

		// 重复登记不改原来的
		_, err = repo.Save(ctx, newDatabase(t, "shop_biz_01", true))
		require.Equal(t, biz.ErrDatabaseExists, err)
		items, err = repo.List(ctx)
		require.NoError(t, err)
		require.Len(t, items, 2)
		assertDatabase(t, items[0], "shop_biz_01", false, 2, at)
		assertDatabase(t, items[1], "shop_biz_02", true, 0, at)

		// 只改指定的那个库；改成一样的值也算成功
		later := at.Add(time.Minute)
		for range 2 {
			d, err = repo.Update(ctx, &biz.Database{Name: "shop_biz_02", AcceptNewTenant: false, UpdatedAt: later})
			require.NoError(t, err)
			assertDatabase(t, d, "shop_biz_02", false, 0, later)
		}
		d, err = repo.Update(ctx, &biz.Database{Name: "shop_biz_01", AcceptNewTenant: true, UpdatedAt: later})
		require.NoError(t, err)
		assertDatabase(t, d, "shop_biz_01", true, 2, later)

		_, err = repo.Update(ctx, &biz.Database{Name: "shop_biz_99", AcceptNewTenant: true, UpdatedAt: later})
		require.Equal(t, biz.ErrDatabaseNotFound, err)
		items, err = repo.List(ctx)
		require.NoError(t, err)
		require.Len(t, items, 2, "updating does not register")
		assertDatabase(t, items[0], "shop_biz_01", true, 2, later)
		assertDatabase(t, items[1], "shop_biz_02", false, 0, later)
	})
}

// TestDatabaseRepoSaveConcurrently 检查同时登记同一个库时只有一个成功，其他的都是 biz.ErrDatabaseExists。
func TestDatabaseRepoSaveConcurrently(t *testing.T) {
	dbs, _ := plain.Open(t)
	repo := NewDatabaseRepo()
	d := newDatabase(t, "shop_biz_01", false)
	errs := make([]error, 8)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			ctx := idb.WithManager(t.Context(), dbs)
			ctx, release, err := idb.Public.WithDB(ctx)
			if err != nil {
				errs[i] = err
				return
			}
			defer release()
			_, errs[i] = repo.Save(ctx, d)
		})
	}
	wg.Wait()
	saved := 0
	for _, err := range errs {
		if err == nil {
			saved++
			continue
		}
		assert.Equal(t, biz.ErrDatabaseExists, err)
	}
	assert.Equal(t, 1, saved)
}

// TestDatabaseRepoStorageErrors 检查库出错时（这里是表没了）返回库的错误，不当成登记过或没登记过。
func TestDatabaseRepoStorageErrors(t *testing.T) {
	dbs, _ := plain.Open(t)
	idbtest.Public(t, dbs, func(ctx context.Context) {
		db, err := idb.Public.DB(ctx)
		require.NoError(t, err)
		repo := NewDatabaseRepo()
		d := newDatabase(t, "shop_biz_01", false)
		require.NoError(t, db.WithContext(ctx).Exec("DROP TABLE business_database").Error)

		_, err = repo.Save(ctx, d)
		require.ErrorContains(t, err, `tenants: add database "shop_biz_01"`)
		assert.NotErrorIs(t, err, biz.ErrDatabaseExists)
		_, err = repo.Update(ctx, d)
		require.ErrorContains(t, err, `tenants: update database "shop_biz_01"`)
		assert.NotErrorIs(t, err, biz.ErrDatabaseNotFound)
		_, err = repo.List(ctx)
		require.ErrorContains(t, err, "tenants: list databases")
	})
}
