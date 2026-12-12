//go:build integration

package database

import (
	"bytes"
	"log/slog"
	"testing"
	"time"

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
	_, err = open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Env: mysqlDB.openEnv(t, cfg.FormatDSN(), false), Logger: slog.New(slog.DiscardHandler),
	})
	assert.EqualError(t, err, `database queue.default: mysql sql_mode "NO_ENGINE_SUBSTITUTION" is not strict, `+
		`the queue needs STRICT_TRANS_TABLES so that a message too long is rejected instead of truncated: `+
		`set it on the server or add sql_mode=TRADITIONAL to the dsn`)
}

func TestMySQLMessageTooLong(t *testing.T) {
	c := newConn(t, mysqlDB, map[string]int{"orders": 1}, 0)
	err := c.Publish(t.Context(), []mqueue.Record{{Topic: "orders", Value: make([]byte, 16<<20), Time: time.Now()}})
	assert.ErrorContains(t, err, "Data too long for column 'msg_value'", "rejected, not truncated")
}

func TestMySQLClock(t *testing.T) {
	c := newConn(t, mysqlDB, map[string]int{"orders": 1}, 0)
	var micros int64
	require.NoError(t, c.db.Raw(mysql.timeSQL()).Scan(&micros).Error)
	assert.WithinDuration(t, time.UnixMicro(micros), c.clock.now(), 100*time.Millisecond, "now follows the database clock")

	// 假装数据库的时钟比本机快一小时
	c.clock.query = mysql.timeSQL() + " + 3600000000"
	c.clock.synced = time.Time{}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.WithinDuration(t, time.UnixMicro(micros).Add(time.Hour), c.clock.now(), time.Second)
}

// TestMySQLUnchangedRenewal 续期写的过期时间和原来一样时（同一毫秒里续期两次），MySQL 的 UPDATE 返回 0 行，
// 不能当成成员过期了、锁丢了。用触发器让过期时间永远不变来模拟。
func TestMySQLUnchangedRenewal(t *testing.T) {
	c := newConn(t, mysqlDB, map[string]int{"orders": 1}, 0)
	for _, table := range []string{"mqueue_members", "mqueue_claims"} {
		require.NoError(t, c.db.Exec("CREATE TRIGGER "+table+"_keep_expires BEFORE UPDATE ON "+table+
			" FOR EACH ROW SET NEW.expires_at = OLD.expires_at").Error)
	}
	var logs bytes.Buffer // slog 的 TextHandler 自己加锁写入
	c.logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelWarn}))
	claims, stop := consume(t, c, "g", 3*time.Second)
	var cl mqueue.Claim
	select {
	case cl = <-claims:
	case <-time.After(3 * time.Second):
		t.Fatal("partition not claimed")
	}
	assert.NoError(t, cl.Commit(t.Context(), "0"), "commit while the lock is held")
	time.Sleep(300 * time.Millisecond) // 几次心跳
	require.NoError(t, stop())
	assert.Empty(t, logs.String(), "no rejoin, no lost lock")
}
