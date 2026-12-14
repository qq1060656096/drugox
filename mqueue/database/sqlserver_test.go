//go:build integration

package database

import (
	"database/sql"
	"testing"

	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/internal/testutil"
	mdbsqlserver "github.com/qq1060656096/drugox/mdb/sqlserver" // 同时注册 mdb 的 sqlserver 驱动
)

// sqlserverDB 在 DRUGOX_TEST_SQLSERVER_DSN 指向的 SQL Server 上给每个测试建一个新库，测试结束时删除。
var sqlserverDB = testDB{name: "sqlserver", newDSN: func(t *testing.T) string {
	dsn, _, _ := sqlserverDatabase(t)
	return dsn
}}

// 集成测试时驱动的测试也在 SQL Server 上跑一遍。
func init() { testDBs = append(testDBs, sqlserverDB) }

// sqlserverDatabase 建一个随机名字的库，测试结束时删除。返回连接它的 DSN、带方括号的库名（可以直接写进 SQL）
// 和连着服务器的管理连接。
func sqlserverDatabase(t *testing.T) (dsn, ident string, admin *sql.DB) {
	t.Helper()
	server := testutil.SQLServerDSN(t)
	admin, err := sql.Open("sqlserver", server)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	name := testutil.RandomName(t, "drugox_mqueue")
	ident = "[" + name + "]"
	_, err = admin.Exec("CREATE DATABASE " + ident)
	require.NoError(t, err)
	t.Cleanup(func() {
		// 连接池里可能还有停在这个库上的连接，先断开它们再删库
		_, err := admin.Exec("ALTER DATABASE " + ident + " SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE " + ident)
		assert.NoError(t, err)
	})
	dsn, err = mdbsqlserver.Driver{}.DSNWithDatabase(server, name)
	require.NoError(t, err)
	return dsn, ident, admin
}

func TestSQLServerDelayedDurabilityForced(t *testing.T) {
	dsn, ident, admin := sqlserverDatabase(t)
	_, err := admin.Exec("ALTER DATABASE " + ident + " SET DELAYED_DURABILITY = FORCED")
	require.NoError(t, err)
	assert.EqualError(t, settingsError(t, sqlserverDB, dsn), "database queue.default: sqlserver delayed durability is forced, "+
		"the queue needs it disabled so that a sent message survives a crash: run ALTER DATABASE ... SET DELAYED_DURABILITY = DISABLED")

	_, err = admin.Exec("ALTER DATABASE " + ident + " SET DELAYED_DURABILITY = ALLOWED")
	require.NoError(t, err)
	c, err := open(sqlserverDB.openEnv(t, dsn, false))
	require.NoError(t, err)
	assert.NoError(t, checkSQLServer(c.db), "allowed only delays the transactions that ask for it")
}

// TestSQLServerNoCount NOCOUNT 打开时语句不返回影响的行数，检查设置时报错。在事务里测，事务内一直是同一个连接。
func TestSQLServerNoCount(t *testing.T) {
	c := newConn(t, sqlserverDB, map[string]int{"orders": 1}, 0)
	err := c.db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec("SET NOCOUNT ON").Error)
		return checkSQLServer(tx)
	})
	assert.EqualError(t, err, "sqlserver nocount is on, the queue needs it off to know how many rows a statement changed: "+
		"remove 512 from the server's user options")
	assert.NoError(t, checkSQLServer(c.db), "nocount is off by default")
}

func TestSQLServerClock(t *testing.T) {
	testClock(t, newConn(t, sqlserverDB, map[string]int{"orders": 1}, 0), sqlserver)
}
