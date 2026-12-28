package data

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
)

// TestBusinessConnection 检查入口选一次库后，仓储的普通写入、GORM 事务、idb 事务都访问同一个业务库。
// 在事务里用仓储写、用原生句柄读，回滚后再通过仓储检查结果。
func TestBusinessConnection(t *testing.T) {
	repo, dbs := newRepo(t)
	ctx, cancel := context.WithTimeout(idbtest.Context(t, 1), 10*time.Second)
	defer cancel()
	ctx = idb.Public.WithDB(ctx, dbs.MustDefault().DB())

	pool, err := dbs.MustConn(idb.BusinessGroup, "shop_biz_01").DB().DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(2)
	ctx, err = idb.WithBusiness(ctx, dbs, idb.BusinessConfig{})
	require.NoError(t, err)
	require.Zero(t, pool.Stats().InUse)
	db, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	// 路由变动留到下次选库。这次事务必须和第一次普通写入在同一个库。
	saved := save(t, repo, ctx, biz.CreateGoodsParams{Name: "Pen", Price: new(int64(100))})
	require.NoError(t, dbs.MustDefault().DB().WithContext(ctx).Exec("UPDATE tenant SET db_name = ? WHERE tenant_id = ?", "shop_biz_02", 1).Error)
	check := func(tx *gorm.DB, name string) {
		t.Helper()
		var got string
		require.NoError(t, tx.Raw("SELECT name FROM goods WHERE tenant_id = ? AND goods_id = ?", 1, saved.ID).Scan(&got).Error)
		assert.Equal(t, name, got)
	}
	change := *saved
	change.Name = "Pencil"

	require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
		_, err := repo.Update(idb.Business.WithDB(ctx, tx), &change)
		require.NoError(t, err)
		check(tx, change.Name)
		return assert.AnError
	}), assert.AnError)
	check(db, saved.Name)

	require.NoError(t, idb.Business.Transaction(ctx, func(tx context.Context) error {
		bound, err := idb.Business.DB(tx)
		require.NoError(t, err)
		again, err := idb.Business.DB(ctx)
		require.NoError(t, err)
		require.NotSame(t, bound.Statement.ConnPool, again.Statement.ConnPool)
		require.Same(t, db.Statement.ConnPool, again.Statement.ConnPool)
		_, err = repo.Update(tx, &change)
		return err
	}))
	check(db, change.Name)

	tx := db.Begin()
	require.NoError(t, tx.Error)
	defer tx.Rollback()
	_, err = repo.Update(idb.Business.WithDB(ctx, tx), saved)
	require.NoError(t, err)
	check(tx, saved.Name)
	require.NoError(t, tx.Rollback().Error)
	got, err := repo.FindByID(ctx, saved.ID)
	require.NoError(t, err)
	assert.Equal(t, change.Name, got.Name)
	after, err := idb.Business.DB(ctx)
	require.NoError(t, err)
	assert.Same(t, db.Statement.ConnPool, after.Statement.ConnPool)

	assert.Zero(t, pool.Stats().InUse)
}
