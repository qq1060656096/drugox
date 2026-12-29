//go:build integration

package sqlserver_test

import (
	"database/sql"
	"testing"

	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/sqlserver"
)

// newDatabase 新建一个有 items 表的库，表里有一行 id=1、owner=<库名>，测试结束时删除，返回库名。
func newDatabase(t *testing.T, admin *sql.DB) string {
	t.Helper()
	name := testutil.RandomName(t, "drugox_mdb")
	ident := "[" + name + "]"
	_, err := admin.Exec("CREATE DATABASE " + ident)
	require.NoError(t, err)
	t.Cleanup(func() {
		// 连接池里可能还有停在这个库上的连接，先断开它们再删库
		_, err := admin.Exec("ALTER DATABASE " + ident + " SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE " + ident)
		assert.NoError(t, err)
	})
	_, err = admin.Exec("CREATE TABLE " + ident + ".dbo.items (id BIGINT IDENTITY(1,1) PRIMARY KEY, owner NVARCHAR(64) NOT NULL)")
	require.NoError(t, err)
	_, err = admin.Exec("INSERT INTO "+ident+".dbo.items (owner) VALUES (@p1)", name)
	require.NoError(t, err)
	return name
}

// openAdmin 连到 dsn，用来建、删库，测试结束时关闭。
func openAdmin(t *testing.T, dsn string) *sql.DB {
	t.Helper()
	admin, err := sql.Open("sqlserver", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	return admin
}

// TestIntegrationUse 用共用的套件验证 SQL Server 驱动。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.SQLServerDSN(t)
	admin := openAdmin(t, dsn)
	mdbtest.Run(t, mdbtest.Backend{
		Driver:          sqlserver.Name,
		DSN:             dsn,
		NewDatabase:     func(t *testing.T) string { return newDatabase(t, admin) },
		CurrentDatabase: "SELECT DB_NAME()",
		ConnID:          "SELECT @@SPID",
	})
}

// TestIntegrationCreateWithID 验证按别的列判断冲突时，自己指定的自增 ID 原样写入；撞上的是主键时返回错误，不会当成已经存在。
func TestIntegrationCreateWithID(t *testing.T) {
	dsn := testutil.SQLServerDSN(t)
	name := newDatabase(t, openAdmin(t, dsn))
	dsn, err := sqlserver.Driver{}.DSNWithDatabase(dsn, name)
	require.NoError(t, err)
	db, err := gorm.Open(sqlserver.Driver{}.Dialector(t.Context(), dsn))
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })

	insert := func(item mdbtest.Item) *gorm.DB {
		return db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "owner"}}, DoNothing: true}).Create(&item)
	}
	res := insert(mdbtest.Item{ID: 7, Owner: "a"})
	require.NoError(t, res.Error)
	assert.EqualValues(t, 1, res.RowsAffected)

	res = insert(mdbtest.Item{ID: 8, Owner: "a"})
	require.NoError(t, res.Error)
	assert.Zero(t, res.RowsAffected, "owner exists")

	assert.ErrorContains(t, insert(mdbtest.Item{ID: 7, Owner: "b"}).Error, "PRIMARY KEY", "id exists")

	var ids []int64
	require.NoError(t, db.Model(&mdbtest.Item{}).Order("id").Pluck("id", &ids).Error)
	assert.Equal(t, []int64{1, 7}, ids)
}
