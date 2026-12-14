//go:build integration

package database

import (
	"testing"

	gomysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	_ "github.com/qq1060656096/drugox/mdb/mysql" // 注册 mdb 的 mysql 驱动
	"github.com/qq1060656096/drugox/mqueue"
)

// mysqlDB 在 DRUGOX_TEST_MYSQL_DSN 指向的 MySQL 上给每个测试建一个新库，测试结束时删除。
var mysqlDB = testDB{name: "mysql", newDSN: func(t *testing.T) string {
	dsn := testutil.MySQLDSN(t)
	return testutil.DSNWithDatabase(t, dsn, testutil.CreateDatabase(t, dsn, "drugox_mqueue"))
}}

// 集成测试时驱动的测试也在 MySQL 上跑一遍。
func init() { testDBs = append(testDBs, mysqlDB) }

func TestMySQLNotStrict(t *testing.T) {
	cfg, err := gomysql.ParseDSN(mysqlDB.newDSN(t))
	require.NoError(t, err)
	cfg.Params = map[string]string{"sql_mode": "'NO_ENGINE_SUBSTITUTION'"}
	assert.EqualError(t, settingsError(t, mysqlDB, cfg.FormatDSN()), `database queue.default: mysql sql_mode "NO_ENGINE_SUBSTITUTION" is not strict, `+
		`the queue needs STRICT_TRANS_TABLES so that a message too long is rejected instead of truncated: `+
		`set it on the server or add sql_mode=TRADITIONAL to the dsn`)
}

func TestMySQLMessageTooLong(t *testing.T) {
	c := newConn(t, mysqlDB, map[string]int{"orders": 1}, 0)
	err := c.Send(t.Context(), "default", []mqueue.Record{{Topic: "orders", Value: make([]byte, 16<<20)}})
	assert.ErrorContains(t, err, "Data too long for column 'msg_value'", "rejected, not truncated")
}

func TestMySQLClock(t *testing.T) {
	testClock(t, newConn(t, mysqlDB, map[string]int{"orders": 1}, 0), mysql)
}

// TestMySQLCaseSensitiveNames topic 名区分大小写：ascii_bin 按字节比较，orders 和 Orders 是两个 topic。
func TestMySQLCaseSensitiveNames(t *testing.T) {
	c := newConn(t, mysqlDB, map[string]int{"orders": 1, "Orders": 2}, 0)
	sts, err := c.Topics(t.Context(), []string{"orders", "Orders"})
	require.NoError(t, err)
	assert.Equal(t, 1, sts[0].Partitions)
	assert.Equal(t, 2, sts[1].Partitions)
}
