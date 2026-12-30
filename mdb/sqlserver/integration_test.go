//go:build integration

package sqlserver_test

import (
	"database/sql"
	"fmt"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb"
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

// TestIntegrationInsertTrigger 验证表上有 INSERT 触发器时照样能新建，取回的值属于自己这一行。
func TestIntegrationInsertTrigger(t *testing.T) {
	dsn := testutil.SQLServerDSN(t)
	admin := openAdmin(t, dsn)
	name := newDatabase(t, admin)
	dsn, err := sqlserver.Driver{}.DSNWithDatabase(dsn, name)
	require.NoError(t, err)
	db, err := gorm.Open(sqlserver.Driver{}.Dialector(t.Context(), dsn), &gorm.Config{Logger: logger.Discard})
	require.NoError(t, err)
	pool, err := db.DB()
	require.NoError(t, err)
	t.Cleanup(func() { _ = pool.Close() })
	for _, stmt := range []string{
		"CREATE TABLE tokens (id UNIQUEIDENTIFIER NOT NULL PRIMARY KEY DEFAULT NEWID(), owner NVARCHAR(64) NOT NULL, created_at DATETIME2(7) NOT NULL DEFAULT SYSUTCDATETIME())",
		"CREATE TABLE codes (code NVARCHAR(20) NOT NULL PRIMARY KEY, owner NVARCHAR(64) NOT NULL)",
		// 审计表的自增 ID 从 1000 开始，触发器写多行：拿错了作用域就会得到它的 ID
		"CREATE TABLE audits (id BIGINT IDENTITY(1000,1) PRIMARY KEY, source NVARCHAR(64) NOT NULL)",
		"CREATE UNIQUE INDEX uk_items_owner ON items (owner)",
		"CREATE TRIGGER trg_items ON items AFTER INSERT, UPDATE AS BEGIN INSERT INTO audits (source) SELECT owner FROM inserted; INSERT INTO audits (source) VALUES ('extra'); END",
		"CREATE TRIGGER trg_tokens ON tokens AFTER INSERT AS INSERT INTO audits (source) SELECT owner FROM inserted",
		"CREATE TRIGGER trg_codes ON codes AFTER INSERT AS INSERT INTO audits (source) SELECT owner FROM inserted",
	} {
		require.NoError(t, db.Exec(stmt).Error, stmt)
	}
	owner := func(id int64) (owner string) {
		t.Helper()
		require.NoError(t, db.Model(&mdbtest.Item{}).Where("id = ?", id).Pluck("owner", &owner).Error)
		return owner
	}
	onOwner := clause.OnConflict{Columns: []clause.Column{{Name: "owner"}}, DoNothing: true}

	t.Run("identity", func(t *testing.T) {
		item := mdbtest.Item{Owner: "one"}
		res := db.Create(&item)
		require.NoError(t, res.Error)
		assert.EqualValues(t, 1, res.RowsAffected)
		assert.Equal(t, "one", owner(item.ID))
	})
	t.Run("many rows", func(t *testing.T) {
		items := make([]mdbtest.Item, 1000)
		for i := range items {
			items[i].Owner = fmt.Sprintf("many %d", i)
		}
		res := db.Create(&items)
		require.NoError(t, res.Error)
		assert.EqualValues(t, len(items), res.RowsAffected)
		var saved []mdbtest.Item
		require.NoError(t, db.Where("owner LIKE 'many %'").Find(&saved).Error)
		assert.ElementsMatch(t, saved, items)
	})
	t.Run("given id", func(t *testing.T) {
		item := mdbtest.Item{ID: 50000, Owner: "given"}
		require.NoError(t, db.Create(&item).Error)
		assert.Equal(t, "given", owner(50000))
	})
	t.Run("on conflict", func(t *testing.T) {
		item := mdbtest.Item{Owner: "conflict"}
		res := db.Clauses(onOwner).Create(&item)
		require.NoError(t, res.Error)
		assert.EqualValues(t, 1, res.RowsAffected)
		assert.Equal(t, "conflict", owner(item.ID))
		res = db.Clauses(onOwner).Create(&mdbtest.Item{Owner: "conflict"})
		require.NoError(t, res.Error)
		assert.Zero(t, res.RowsAffected)
		require.NoError(t, db.Save(&mdbtest.Item{ID: item.ID, Owner: "saved"}).Error)
		assert.Equal(t, "saved", owner(item.ID))
	})
	t.Run("transaction", func(t *testing.T) {
		require.NoError(t, db.Transaction(func(tx *gorm.DB) error {
			for _, o := range []string{"tx 1", "tx 2"} { // 同一条连接上连着新建
				item := mdbtest.Item{Owner: o}
				require.NoError(t, tx.Create(&item).Error)
				var got string
				require.NoError(t, tx.Model(&item).Pluck("owner", &got).Error)
				assert.Equal(t, o, got)
			}
			err := tx.Create(&mdbtest.Item{Owner: "tx 1"}).Error
			require.Error(t, err)
			assert.True(t, mdb.IsDuplicatedKey(tx, err), "%v", err)
			return tx.Create(&mdbtest.Item{Owner: "tx 3"}).Error
		}))
		var n int64
		require.NoError(t, db.Model(&mdbtest.Item{}).Where("owner LIKE 'tx %'").Count(&n).Error)
		assert.EqualValues(t, 3, n)
	})
	t.Run("xact abort", func(t *testing.T) { // 事务已经被回滚，不能再插入到事务外面
		err := db.Transaction(func(tx *gorm.DB) error {
			require.NoError(t, tx.Exec("SET XACT_ABORT ON").Error)
			return tx.Create(&mdbtest.Item{Owner: "xact abort"}).Error
		})
		require.ErrorContains(t, err, "cannot insert into a table with triggers while XACT_ABORT is ON")
		var n int64
		require.NoError(t, db.Model(&mdbtest.Item{}).Where("owner = ?", "xact abort").Count(&n).Error)
		assert.Zero(t, n)
	})
	t.Run("database defaults", func(t *testing.T) {
		type token struct {
			ID        string `gorm:"primaryKey;default:NEWID()"`
			Owner     string
			CreatedAt time.Time `gorm:"autoCreateTime:false;default:SYSUTCDATETIME()"`
		}
		tokens := []token{{Owner: "a"}, {Owner: "b"}, {Owner: "c"}}
		require.NoError(t, db.Create(&tokens).Error)
		for _, want := range tokens {
			assert.NotZero(t, want.CreatedAt)
			var n int64
			require.NoError(t, db.Model(&token{}).Where("owner = ? AND created_at = ?", want.Owner, want.CreatedAt).Count(&n).Error)
			assert.EqualValues(t, 1, n, want.Owner)
		}
	})
	t.Run("no generated columns", func(t *testing.T) {
		type code struct {
			Code  string `gorm:"primaryKey"`
			Owner string
		}
		require.NoError(t, db.Create(&[]code{{"x", "a"}, {"y", "b"}}).Error)
	})
}
