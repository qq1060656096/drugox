//go:build integration

package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/internal/testutil"
	mdbsqlserver "github.com/qq1060656096/drugox/mdb/sqlserver" // 同时注册 mdb 的 sqlserver 驱动
	"github.com/qq1060656096/drugox/mqueue"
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
	_, err = open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Env: sqlserverDB.openEnv(t, dsn, false), Logger: slog.New(slog.DiscardHandler),
	})
	assert.EqualError(t, err, "database queue.default: sqlserver delayed durability is forced, the queue needs it disabled so that "+
		"a published message survives a crash: run ALTER DATABASE ... SET DELAYED_DURABILITY = DISABLED")

	_, err = admin.Exec("ALTER DATABASE " + ident + " SET DELAYED_DURABILITY = ALLOWED")
	require.NoError(t, err)
	_, err = open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Env: sqlserverDB.openEnv(t, dsn, false), Logger: slog.New(slog.DiscardHandler),
	})
	assert.NoError(t, err, "allowed only delays the transactions that ask for it")
}

// TestSQLServerNoCount NOCOUNT 打开时语句不返回影响的行数，打开连接时报错。在事务里测，事务内一直是同一个连接。
func TestSQLServerNoCount(t *testing.T) {
	c := newConn(t, sqlserverDB, map[string]int{"orders": 1}, 0)
	err := c.db.Transaction(func(tx *gorm.DB) error {
		require.NoError(t, tx.Exec("SET NOCOUNT ON").Error)
		res := tx.Exec("UPDATE mqueue_partitions SET next_seq = next_seq WHERE topic = 'orders'")
		require.NoError(t, res.Error)
		assert.Zero(t, res.RowsAffected, "no row counts with nocount on")
		return checkSQLServer(tx)
	})
	assert.EqualError(t, err, "sqlserver nocount is on, the queue needs it off to know how many rows a statement changed: "+
		"remove 512 from the server's user options")
	assert.NoError(t, checkSQLServer(c.db), "nocount is off by default")
}

func TestSQLServerClock(t *testing.T) {
	c := newConn(t, sqlserverDB, map[string]int{"orders": 1}, 0)
	var micros int64
	require.NoError(t, c.db.Raw(sqlserver.timeSQL()).Scan(&micros).Error)
	assert.WithinDuration(t, time.UnixMicro(micros), c.clock.now(), 100*time.Millisecond, "now follows the database clock")

	// 假装数据库的时钟比本机快一小时
	c.clock.query = sqlserver.timeSQL() + " + 3600000000"
	c.clock.synced = time.Time{}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.WithinDuration(t, time.UnixMicro(micros).Add(time.Hour), c.clock.now(), time.Second)
}

// TestSQLServerConcurrent 多个连接同时写同一行：同时插入同一个主键时不死锁、不报主键冲突；
// 同时往一个分区发送时序号连续不重复。READ_COMMITTED_SNAPSHOT 打开、关闭时各跑一遍。
func TestSQLServerConcurrent(t *testing.T) {
	for _, rcsi := range []bool{false, true} {
		t.Run(fmt.Sprintf("read committed snapshot %v", rcsi), func(t *testing.T) {
			dsn, ident, admin := sqlserverDatabase(t)
			if rcsi {
				_, err := admin.Exec("ALTER DATABASE " + ident + " SET READ_COMMITTED_SNAPSHOT ON WITH ROLLBACK IMMEDIATE")
				require.NoError(t, err)
			}
			mc, err := open(mqueue.DriverConfig{
				Name: "default", Options: testOptions(), Env: sqlserverDB.openEnv(t, dsn, true), Logger: slog.New(slog.DiscardHandler),
			})
			require.NoError(t, err)
			c := mc.(*conn)
			var on bool
			require.NoError(t, c.db.Raw("SELECT is_read_committed_snapshot_on FROM sys.databases WHERE database_id = DB_ID()").Scan(&on).Error)
			require.Equal(t, rcsi, on)

			const workers, rounds = 8, 50
			run := func(name string, fn func(round int) error) {
				t.Helper()
				for round := range rounds {
					var wg sync.WaitGroup
					errs := make(chan error, workers)
					for range workers {
						wg.Go(func() { errs <- fn(round) })
					}
					wg.Wait()
					close(errs)
					for err := range errs {
						require.NoError(t, err, "%s round %d", name, round)
					}
				}
			}
			run("create topics", func(round int) error {
				return c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: fmt.Sprintf("t%d", round), Partitions: 4}})
			})
			run("commit offsets", func(round int) error {
				return c.CommitOffset(t.Context(), fmt.Sprintf("g%d", round), "t0", 0, "7")
			})
			run("publish", func(int) error {
				return c.Publish(t.Context(), []mqueue.Record{{Topic: "t0", Value: []byte("x"), Time: time.Now()}})
			})

			var parts, offsets, next, count int64
			require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_partitions").Scan(&parts).Error)
			require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_offsets WHERE next_seq = 8").Scan(&offsets).Error)
			require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = 't0' AND part = 0").Scan(&next).Error)
			require.NoError(t, c.db.Raw("SELECT COUNT(DISTINCT seq) FROM mqueue_records WHERE topic = 't0'").Scan(&count).Error)
			assert.Equal(t, int64(rounds*4), parts)
			assert.Equal(t, int64(rounds), offsets)
			assert.Equal(t, int64(workers*rounds), next)
			assert.Equal(t, int64(workers*rounds), count)
		})
	}
}

// TestSQLServerCanceledTransaction 发送的事务在等分区行的锁时 ctx 被取消：语句中止、事务回滚，连接回到连接池后马上接着用。
// 加 -race 时检查 go-mssqldb 回滚后没有还在读这个连接的 goroutine，见 conn.transaction。用 cancel 不用超时：
// context.DeadlineExceeded 实现了 net.Error，go-mssqldb 碰到它直接把连接当成坏的丢掉，不回滚。
func TestSQLServerCanceledTransaction(t *testing.T) {
	dsn := sqlserverDB.newDSN(t)
	spec := mqueue.TopicSpec{Name: "orders", Partitions: 1}
	mc, err := open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Topics: []mqueue.TopicSpec{spec},
		Env: sqlserverDB.openEnv(t, dsn, true), Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	require.NoError(t, mc.CreateTopics(t.Context(), []mqueue.TopicSpec{spec}))
	c := mc.(*conn)
	pool, err := c.db.DB()
	require.NoError(t, err)
	pool.SetMaxOpenConns(1) // 队列只有一个连接，取消后的下一条语句一定用回滚的那个连接
	other, err := sqlserverDB.openEnv(t, dsn, false).DB("queue", "default")
	require.NoError(t, err)

	const rounds = 20
	for round := range rounds {
		blocker := other.Begin() // 另一个连接池里的事务锁住分区行
		require.NoError(t, blocker.Exec("UPDATE mqueue_partitions SET next_seq = next_seq WHERE topic = 'orders'").Error)
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(20*time.Millisecond, cancel)
		err := c.Publish(ctx, []mqueue.Record{{Topic: "orders", Value: []byte("x"), Time: time.Now()}})
		require.ErrorIs(t, err, context.Canceled, "round %d", round)
		var one int
		require.NoError(t, c.db.Raw("SELECT 1").Scan(&one).Error, "round %d", round)
		require.NoError(t, blocker.Rollback().Error)
		require.NoError(t, c.Publish(t.Context(), []mqueue.Record{{Topic: "orders", Value: []byte("y"), Time: time.Now()}}), "round %d", round)
	}
	var next, count int64
	require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = 'orders'").Scan(&next).Error)
	require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_records WHERE topic = 'orders'").Scan(&count).Error)
	assert.Equal(t, int64(rounds), next, "the canceled publishes were rolled back")
	assert.Equal(t, int64(rounds), count)
}
