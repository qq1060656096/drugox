//go:build integration

package database

import (
	"database/sql"
	"log/slog"
	"net/url"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib" // 注册 database/sql 的 pgx 驱动，建、删 schema 用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	mdbpostgres "github.com/qq1060656096/drugox/mdb/postgres" // 同时注册 mdb 的 postgres 驱动
	"github.com/qq1060656096/drugox/mqueue"
)

// postgresDB 在 DRUGOX_TEST_POSTGRES_DSN 指向的 PostgreSQL 上给每个测试建一个新 schema，测试结束时删除。
// mdb 的 postgres 驱动里库就是 schema，DSN 加上 search_path 后表建在这个 schema 里。
var postgresDB = testDB{name: "postgres", newDSN: func(t *testing.T) string {
	return postgresSchemaDSN(t, testutil.PostgresDSN(t))
}}

// 集成测试时驱动的测试也在 PostgreSQL 上跑一遍。
func init() { testDBs = append(testDBs, postgresDB) }

// postgresSchemaDSN 在 dsn 指向的库里建一个随机名字的 schema，测试结束时删除，返回 search_path 是它的 DSN。
func postgresSchemaDSN(t *testing.T, dsn string) string {
	t.Helper()
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	name := testutil.RandomName(t, "drugox_mqueue")
	_, err = admin.Exec(`CREATE SCHEMA "` + name + `"`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(`DROP SCHEMA IF EXISTS "` + name + `" CASCADE`)
		assert.NoError(t, err)
	})
	out, err := mdbpostgres.Driver{}.DSNWithDatabase(dsn, name)
	require.NoError(t, err)
	return out
}

// withParam 在 dsn 上加一个连接参数，dsn 可以是 URL 或 keyword/value 格式。pgx 把不认识的参数当成连接时设置的运行参数。
func withParam(dsn, key, value string) string {
	if strings.Contains(dsn, "://") {
		sep := "?"
		if strings.Contains(dsn, "?") {
			sep = "&"
		}
		return dsn + sep + key + "=" + url.QueryEscape(value)
	}
	return dsn + " " + key + "='" + value + "'"
}

func TestPostgresSynchronousCommitOff(t *testing.T) {
	dsn := withParam(postgresDB.newDSN(t), "synchronous_commit", "off")
	_, err := open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Env: postgresDB.openEnv(t, dsn, false), Logger: slog.New(slog.DiscardHandler),
	})
	assert.EqualError(t, err, "database queue.default: postgres synchronous_commit is off, the queue needs it on so that "+
		"a published message survives a crash: set it on the server or add synchronous_commit=on to the dsn")
}

// TestPostgresRepeatableReadDefault 服务器默认的隔离级别是 REPEATABLE READ 时，事务仍然用 READ COMMITTED：
// 多个连接同时往同一个分区发送都成功，序号连续不重复。
func TestPostgresRepeatableReadDefault(t *testing.T) {
	dsn := withParam(postgresDB.newDSN(t), "default_transaction_isolation", "repeatable read")
	spec := mqueue.TopicSpec{Name: "orders", Partitions: 1}
	mc, err := open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Topics: []mqueue.TopicSpec{spec},
		Env: postgresDB.openEnv(t, dsn, true), Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	require.NoError(t, mc.CreateTopics(t.Context(), []mqueue.TopicSpec{spec}))
	c := mc.(*conn)
	var level string
	require.NoError(t, c.db.Raw("SELECT current_setting('transaction_isolation')").Scan(&level).Error)
	require.Equal(t, "repeatable read", level, "the session default is repeatable read")

	const senders, each = 8, 20
	errs := make(chan error, senders)
	for range senders {
		go func() {
			var err error
			for range each {
				if err = c.Publish(t.Context(), []mqueue.Record{{Topic: "orders", Value: []byte("x"), Time: time.Now()}}); err != nil {
					break
				}
			}
			errs <- err
		}()
	}
	for range senders {
		require.NoError(t, <-errs, "concurrent publish to one partition")
	}
	var next, count int64
	require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = 'orders'").Scan(&next).Error)
	require.NoError(t, c.db.Raw("SELECT COUNT(DISTINCT seq) FROM mqueue_records WHERE topic = 'orders'").Scan(&count).Error)
	assert.Equal(t, int64(senders*each), next)
	assert.Equal(t, int64(senders*each), count)
}

func TestPostgresClock(t *testing.T) {
	c := newConn(t, postgresDB, map[string]int{"orders": 1}, 0)
	var micros int64
	require.NoError(t, c.db.Raw(postgres.timeSQL()).Scan(&micros).Error)
	assert.WithinDuration(t, time.UnixMicro(micros), c.clock.now(), 100*time.Millisecond, "now follows the database clock")

	// 假装数据库的时钟比本机快一小时
	c.clock.query = postgres.timeSQL() + " + 3600000000"
	c.clock.synced = time.Time{}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.WithinDuration(t, time.UnixMicro(micros).Add(time.Hour), c.clock.now(), time.Second)
}
