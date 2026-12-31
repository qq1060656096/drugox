package database

import (
	"context"
	"errors"
	"log"
	"log/slog"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 mdb 的 sqlite 驱动
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mqueue"
)

// sqliteParams 是队列要求的 SQLite 参数。
const sqliteParams = "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"

// testDB 是跑驱动测试的一种数据库。
type testDB struct {
	name string // mdb 的 driver，也是 Schema 的参数
	// newDSN 建一个新的空库，返回连接它的 DSN。同一个库可以开多个连接池，模拟多个进程。
	newDSN func(t *testing.T) string
}

// testDBs 是跑驱动测试的数据库：默认只有 SQLite；加 -tags integration 时还有 MySQL、PostgreSQL、SQL Server、Oracle，
// 没有设置对应的 DRUGOX_TEST_<数据库>_DSN 时跳过。
var testDBs = []testDB{{name: "sqlite", newDSN: func(t *testing.T) string { return sqliteDSN(t, sqliteParams) }}}

// eachDB 在每种数据库上跑 f，子测试名是数据库名。
func eachDB(t *testing.T, f func(t *testing.T, db testDB)) {
	for _, db := range testDBs {
		t.Run(db.name, func(t *testing.T) { f(t, db) })
	}
}

// sqliteDSN 返回临时目录里一个新 SQLite 库的 DSN，params 是连接参数。
func sqliteDSN(t *testing.T, params string) string {
	return filepath.Join(t.TempDir(), "queue.db") + params
}

// sqliteEnv 用 params 打开一个新的 SQLite 库，不建表。
func sqliteEnv(t *testing.T, params string) mqueue.Env {
	return testDBs[0].openEnv(t, sqliteDSN(t, params), false)
}

// newEnv 建一个新的空库，开一个连接池，migrate 为 true 时执行队列的迁移。
func (db testDB) newEnv(t *testing.T, migrate bool) mqueue.Env {
	return db.openEnv(t, db.newDSN(t), migrate)
}

// openEnv 用 dsn 开一个连接池，分组 queue、连接 default，migrate 为 true 时执行队列的迁移。
func (db testDB) openEnv(t *testing.T, dsn string, migrate bool) mqueue.Env {
	t.Helper()
	dbm, err := mdb.New(t.Context(), mdb.Config{"queue": {"default": {Driver: db.name, DSN: dsn}}})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, dbm.Close()) })
	if migrate {
		db.migrate(t, dbm)
	}
	return mqueue.Env{DB: dbm.Conn}
}

// migrate 像项目那样把 Schema 放进分组 queue 的一个迁移文件，用 mmigrate 执行。
func (db testDB) migrate(t *testing.T, dbm *mdb.Manager) {
	t.Helper()
	schema, err := Schema(db.name)
	require.NoError(t, err)
	name := "queue/000001_20261215_create_mqueue_tables." + Module + "." + db.name + ".sql"
	m := mmigrate.New(dbm, fstest.MapFS{name: {Data: []byte(schema)}}, mmigrate.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, m.Up(t.Context(), mmigrate.Filter{}), "migrate")
}

// testOptions 是测试用的连接参数：轮询很快，让测试跑得快。
func testOptions() map[string]any {
	return map[string]any{"database_group": "queue", "database_connection": "default", "poll_interval": "20ms"}
}

// open 用 env 打开一个连接，topics 是声明的 topic。
func open(env mqueue.Env, topics ...mqueue.TopicSpec) (*conn, error) {
	c, err := driver{}.Open(mqueue.DriverConfig{
		Name: "main", Options: testOptions(), Topics: topics, Env: env, Logger: slog.New(slog.DiscardHandler),
	})
	if err != nil {
		return nil, err
	}
	return c.(*conn), nil
}

// newConn 在 db 的一个新库上打开一个连接，topics 是 topic 名 → 分区数，都已经建好，保留时间都是 retention，时钟已经测过。
// 测试结束时关闭连接。
func newConn(t *testing.T, db testDB, topics map[string]int, retention time.Duration) *conn {
	t.Helper()
	return connOn(t, db.newEnv(t, true), topics, retention)
}

// connOn 同 newConn，但用已经建好表的 env；同一个 env 上的两个连接像两个进程，各自轮询。
func connOn(t *testing.T, env mqueue.Env, topics map[string]int, retention time.Duration) *conn {
	t.Helper()
	var specs []mqueue.TopicSpec
	for name, p := range topics {
		specs = append(specs, mqueue.TopicSpec{Name: name, Partitions: p, Retention: retention})
	}
	c, err := open(env, specs...)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	for _, spec := range specs {
		_, err := c.CreateTopic(t.Context(), spec)
		require.NoError(t, err)
	}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	return c
}

// TestConformance 在每种数据库上跑 mqueue 的一致性测试，每个用例一个新库。
func TestConformance(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		mqueuetest.Run(t, mqueuetest.Backend{
			Driver:     Name,
			Connection: func(*testing.T) map[string]any { return testOptions() },
			Env:        func(t *testing.T) mqueue.Env { return db.newEnv(t, true) },
		})
	})
}

func TestValidateConnection(t *testing.T) {
	cases := []struct {
		name    string
		options map[string]any
		want    []string // 每条错误，空表示通过
	}{
		{"valid", testOptions(), nil},
		{"all missing", map[string]any{}, []string{
			"database_group: required", "database_connection: required", "poll_interval: required",
		}},
		{"empty names", map[string]any{"database_group": "", "database_connection": "", "poll_interval": "1s"}, []string{
			"database_group: required", "database_connection: required",
		}},
		{"zero poll interval", map[string]any{"database_group": "queue", "database_connection": "default", "poll_interval": "0s"},
			[]string{"poll_interval: must be positive"}},
		{"negative poll interval", map[string]any{"database_group": "queue", "database_connection": "default", "poll_interval": "-1s"},
			[]string{"poll_interval: must be positive"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := driver{}.ValidateConnection(c.options)
			if c.want == nil {
				assert.NoError(t, err)
				return
			}
			assert.EqualError(t, err, strings.Join(c.want, "\n"))
		})
	}

	t.Run("unknown options", func(t *testing.T) {
		opts := testOptions()
		opts["dsn"], opts["group"] = "x", "queue"
		assert.Equal(t, []string{"dsn", "group"}, unknownKeys(driver{}.ValidateConnection(opts)))
	})

	t.Run("invalid duration", func(t *testing.T) {
		opts := testOptions()
		opts["poll_interval"] = 200
		assert.EqualError(t, driver{}.ValidateConnection(opts), "poll_interval: duration 200 has no unit, write it with one, such as 30s or 24h")
		opts["database_group"] = map[string]any{}
		assert.EqualError(t, driver{}.ValidateConnection(opts), "database_group: required\n"+
			"database_group: expected type 'string', got unconvertible type 'map[string]interface {}'\n"+
			"poll_interval: duration 200 has no unit, write it with one, such as 30s or 24h")
	})
}

// unknownKeys 返回 err 里所有 *mqueue.UnknownOptionError 的项名。
func unknownKeys(err error) []string {
	var u *mqueue.UnknownOptionError
	switch e := err.(type) {
	case interface{ Unwrap() []error }:
		var out []string
		for _, inner := range e.Unwrap() {
			out = append(out, unknownKeys(inner)...)
		}
		return out
	case nil:
		return nil
	default:
		if errors.As(err, &u) {
			return []string{u.Key}
		}
		return nil
	}
}

func TestValidateProducer(t *testing.T) {
	assert.NoError(t, driver{}.ValidateProducer(nil))
	assert.NoError(t, driver{}.ValidateProducer(map[string]any{}))
	assert.Equal(t, []string{"acks"}, unknownKeys(driver{}.ValidateProducer(map[string]any{"acks": "all"})),
		"producers on the database backend have no options of their own")
}

func TestValidateNames(t *testing.T) {
	for _, name := range []string{"orders", "order.created", "Order_Created-v2", "a", strings.Repeat("t", MaxTopicNameLen)} {
		assert.NoError(t, driver{}.ValidateTopic(name), name)
	}
	for _, name := range []string{"order created", "orders/1", "订单", "it's", strings.Repeat("t", MaxTopicNameLen+1)} {
		assert.Error(t, driver{}.ValidateTopic(name), name)
	}
	assert.NoError(t, driver{}.ValidateGroup(strings.Repeat("g", MaxGroupIDLen)))
	assert.EqualError(t, driver{}.ValidateGroup(strings.Repeat("g", MaxGroupIDLen+1)),
		`name "`+strings.Repeat("g", MaxGroupIDLen+1)+`" is 129 characters long, the database backend allows at most 128`)
	assert.EqualError(t, driver{}.ValidateGroup("order inventory"),
		`invalid name "order inventory", the database backend allows only letters, digits, '.', '_' and '-'`)
}

func TestSchema(t *testing.T) {
	for _, d := range []string{"sqlite", "mysql", "postgres", "sqlserver", "oracle"} {
		t.Run(d, func(t *testing.T) {
			s, err := Schema(d)
			require.NoError(t, err)
			for _, table := range []string{"mqueue_partitions", "mqueue_records", "mqueue_offsets", "mqueue_members", "mqueue_claims"} {
				assert.Contains(t, s, "CREATE TABLE "+table+" (")
			}
			for _, col := range []string{"next_offset", "msg_offset", "msg_key", "msg_value", "headers", "expires_at", "member_id"} {
				assert.Contains(t, s, col)
			}
			// 按成员续期、释放分区锁时走 (group_id, member_id) 索引；MySQL 的索引写在建表语句里
			if d == "mysql" {
				assert.Contains(t, s, "KEY member (group_id, member_id)")
			} else {
				assert.Contains(t, s, "CREATE INDEX mqueue_claims_member ON mqueue_claims (group_id, member_id);")
			}
		})
	}
	_, err := Schema("db2")
	assert.EqualError(t, err, "mqueue database driver does not support db2, only sqlite, mysql, postgres, sqlserver and oracle")
}

func TestOpenErrors(t *testing.T) {
	cases := []struct {
		name string
		env  func(t *testing.T) mqueue.Env
		want string
	}{
		{"no database section", func(*testing.T) mqueue.Env { return mqueue.Env{} },
			"database queue.default: the database section is not configured"},
		{"unknown group", func(t *testing.T) mqueue.Env {
			env := sqliteEnv(t, sqliteParams)
			return mqueue.Env{DB: func(_, name string) (*mdb.Connection, error) { return env.DB("other", name) }}
		}, "database queue.default: mdb: connection not found: other.default"},
		{"not wal", func(t *testing.T) mqueue.Env { return sqliteEnv(t, "?_busy_timeout=5000&_synchronous=FULL") },
			"database queue.default: sqlite journal mode is delete, the queue needs wal: add _journal_mode=WAL to the dsn"},
		{"no busy timeout", func(t *testing.T) mqueue.Env {
			return sqliteEnv(t, "?_journal_mode=WAL&_busy_timeout=0&_synchronous=FULL")
		}, "database queue.default: sqlite busy timeout is 0, the queue needs one: add _busy_timeout=5000 to the dsn"},
		{"synchronous normal", func(t *testing.T) mqueue.Env {
			return sqliteEnv(t, "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=NORMAL")
		}, "database queue.default: sqlite synchronous is 1, the queue needs FULL (2) or EXTRA (3): add _synchronous=FULL to the dsn"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := open(c.env(t))
			assert.EqualError(t, err, c.want)
		})
	}
}

func TestMissingTables(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c, err := open(db.newEnv(t, false))
		require.NoError(t, err, "open does not read the tables")
		want := "database queue.default: table mqueue_partitions does not exist, run migrate up first: the tables of the queue are created " +
			`by a migration in database group queue with the SQL of mqueue/database.Schema("` + db.name + `")`
		_, err = c.Topics(t.Context(), []string{"orders"})
		assert.EqualError(t, err, want)
		_, err = c.CreateTopic(t.Context(), mqueue.TopicSpec{Name: "orders", Partitions: 1})
		assert.EqualError(t, err, want)
		err = c.Send(t.Context(), "default", []mqueue.Record{{Topic: "orders"}})
		assert.EqualError(t, err, want)
		var missing *MissingTablesError
		require.ErrorAs(t, err, &missing)
		assert.Equal(t, &MissingTablesError{Connection: "main", Group: "queue", Database: "default", Driver: db.name}, missing)
	})
}

func TestCreateTopic(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 3}, 0)
		created, err := c.CreateTopic(t.Context(), mqueue.TopicSpec{Name: "orders", Partitions: 5})
		require.NoError(t, err)
		assert.False(t, created, "an existing topic is left as it is")
		created, err = c.CreateTopic(t.Context(), mqueue.TopicSpec{Name: "refunds", Partitions: 2})
		require.NoError(t, err)
		assert.True(t, created)

		sts, err := c.Topics(t.Context(), []string{"orders", "refunds", "missing"})
		require.NoError(t, err)
		assert.Equal(t, []mqueue.TopicStatus{
			{Name: "orders", Exists: true, Partitions: 3, Retention: mqueue.RetentionByConfig},
			{Name: "refunds", Exists: true, Partitions: 2, Retention: mqueue.RetentionByConfig},
			{Name: "missing"},
		}, sts)
	})
}

// recordsOf 返回 n 条发到 topic 的记录，key 是 key，内容是序号。
func recordsOf(topic, key string, n int) []mqueue.Record {
	recs := make([]mqueue.Record, n)
	for i := range recs {
		recs[i] = mqueue.Record{Topic: topic, Key: key, Value: []byte(strconv.Itoa(i))}
	}
	return recs
}

func TestSend(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 3}, 0)
		in := []mqueue.Record{
			{Topic: "orders", Key: "k", Value: []byte("v"), Headers: []mqueue.Header{{Key: "a", Value: []byte("1")}, {Key: "a", Value: []byte("2")}}},
			{Topic: "orders", Key: "k"}, // 没有内容、没有 header
		}
		in = append(in, recordsOf("orders", "k", 250)...) // 超过一条 INSERT 的条数
		before := c.clock.now()
		require.NoError(t, c.Send(t.Context(), "default", in))
		want := mqueue.KeyPartition("k", 3)
		for i, r := range in {
			require.Equal(t, want, r.Partition, "record %d goes to the partition of its key", i)
			require.Equal(t, int64(i), r.Offset, "offsets are consecutive from 0")
			require.False(t, r.Time.Before(before.Add(-time.Second)), "time is filled")
		}

		out, err := c.Read(t.Context(), "orders", want, 0, 1000)
		require.NoError(t, err)
		require.Len(t, out, len(in))
		assert.Equal(t, "k", out[0].Key)
		assert.Equal(t, "v", string(out[0].Value))
		assert.Equal(t, []mqueue.Header{{Key: "a", Value: []byte("1")}, {Key: "a", Value: []byte("2")}}, out[0].Headers,
			"headers keep their order and duplicates")
		assert.True(t, in[0].Time.Equal(out[0].Time), "the time read is the time returned by send")
		assert.Empty(t, out[1].Value)
		assert.Nil(t, out[1].Headers)
		assert.Equal(t, "249", string(out[len(out)-1].Value))

		// 没有 key 的轮流写进各分区
		noKey := recordsOf("orders", "", 6)
		require.NoError(t, c.Send(t.Context(), "default", noKey))
		seen := make(map[int]int)
		for _, r := range noKey {
			seen[r.Partition]++
		}
		assert.Equal(t, map[int]int{0: 2, 1: 2, 2: 2}, seen)
	})
}

func TestSendMissingTopic(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		err := c.Send(t.Context(), "default", []mqueue.Record{{Topic: "orders", Value: []byte("a")}, {Topic: "refunds", Value: []byte("b")}})
		require.ErrorIs(t, err, mqueue.ErrTopicNotFound)
		assert.EqualError(t, err, "mqueue: topic not found in the backend: refunds")
		var n int64
		require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_records").Scan(&n).Error)
		assert.Zero(t, n, "nothing is written")
		sts, err := c.Topics(t.Context(), []string{"refunds"})
		require.NoError(t, err)
		assert.False(t, sts[0].Exists, "sending does not create a topic")
	})
}

// TestSendNotLogged 检查 SQL 日志里没有消息的 key、内容和 header，写入成功、失败都一样；失败时错误照样返回。
func TestSendNotLogged(t *testing.T) {
	var out strings.Builder
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	// 每条 SQL 都记
	c.db = c.db.Session(&gorm.Session{Logger: logger.New(log.New(&out, "", 0), logger.Config{LogLevel: logger.Info})})
	send := func() error {
		return c.Send(t.Context(), "default", []mqueue.Record{{
			Topic: "orders", Key: "private-key", Value: []byte("private-value"), Headers: []mqueue.Header{{Key: "private-header", Value: []byte("x")}},
		}})
	}
	require.NoError(t, send())
	got, err := c.Read(t.Context(), "orders", 0, 0, 10)
	require.NoError(t, err)
	require.Len(t, got, 1)

	require.NoError(t, c.db.Exec("CREATE TRIGGER fail_insert BEFORE INSERT ON mqueue_records BEGIN SELECT RAISE(ABORT, 'disk problem'); END").Error)
	require.ErrorContains(t, send(), "disk problem")
	require.ErrorContains(t, c.SendDeadLetter(t.Context(), got), "disk problem")

	assert.Contains(t, out.String(), "UPDATE mqueue_partitions", "other statements are logged")
	assert.Contains(t, out.String(), "FROM mqueue_records")
	assert.NotContains(t, out.String(), "private-")
}

func TestSendCanceled(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	assert.ErrorIs(t, c.Send(ctx, "default", recordsOf("orders", "k", 1)), context.Canceled)
}

// TestSQLiteSendWait 检查等待写入时响应取消，前一个发送完成后可以继续发送。
func TestSQLiteSendWait(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	c.writer <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, c.Send(ctx, "default", recordsOf("orders", "k", 1)), context.Canceled)
	<-c.writer
	recs := recordsOf("orders", "k", 1)
	require.NoError(t, c.Send(t.Context(), "default", recs))
	assert.Zero(t, recs[0].Offset)
}

func TestInitOffsetsAndLag(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 2}, 0)
		recs := recordsOf("orders", "k", 3)
		require.NoError(t, c.Send(t.Context(), "default", recs))
		p := recs[0].Partition

		lags, err := c.Lag(t.Context(), "nobody", []string{"orders"})
		require.NoError(t, err)
		want := []mqueue.PartitionLag{{Topic: "orders", Partition: 0, Committed: -1}, {Topic: "orders", Partition: 1, Committed: -1}}
		want[p].Lag = 3
		assert.Equal(t, want, lags, "without a commit the lag counts from the oldest kept message")

		n, err := c.InitOffsets(t.Context(), "early", []string{"orders"}, mqueue.OffsetEarliest)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		n, err = c.InitOffsets(t.Context(), "late", []string{"orders"}, mqueue.OffsetLatest)
		require.NoError(t, err)
		assert.Equal(t, 2, n)
		n, err = c.InitOffsets(t.Context(), "early", []string{"orders"}, mqueue.OffsetLatest)
		require.NoError(t, err)
		assert.Zero(t, n, "partitions that have an offset are left as they are")

		lags, err = c.Lag(t.Context(), "early", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, int64(0), lags[p].Committed)
		assert.Equal(t, int64(3), lags[p].Lag)
		lags, err = c.Lag(t.Context(), "late", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, int64(3), lags[p].Committed)
		assert.Zero(t, lags[p].Lag)

		require.NoError(t, c.CommitOffset(t.Context(), "early", "orders", p, 2))
		lags, err = c.Lag(t.Context(), "early", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: p, Committed: 2, Lag: 1}, lags[p])

		_, err = c.InitOffsets(t.Context(), "early", []string{"missing"}, mqueue.OffsetEarliest)
		assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
		_, err = c.Lag(t.Context(), "early", []string{"missing"})
		assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	})
}

func TestReadAndCommitOffset(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 5)))
		out, err := c.Read(t.Context(), "orders", 0, 2, 2)
		require.NoError(t, err)
		require.Len(t, out, 2)
		assert.Equal(t, []int64{2, 3}, []int64{out[0].Offset, out[1].Offset})
		out, err = c.Read(t.Context(), "orders", 0, 5, 10)
		require.NoError(t, err)
		assert.Empty(t, out, "reading at the end returns nothing at once")

		_, err = c.Read(t.Context(), "orders", 1, 0, 10)
		assert.EqualError(t, err, "topic orders has no partition 1")
		assert.EqualError(t, c.CommitOffset(t.Context(), "g", "orders", 1, 0), "topic orders has no partition 1")
		assert.EqualError(t, c.CommitOffset(t.Context(), "g", "orders", 0, -1), "invalid offset -1")
	})
}

// ageRecords 把分区 tp 里 offsets 这几条记录的写入时间改成 age 之前。
func ageRecords(t *testing.T, c *conn, tp topicPartition, offsets []int64, age time.Duration) {
	t.Helper()
	ts := c.clock.now().Add(-age).UnixNano()
	for _, o := range offsets {
		require.NoError(t, c.db.Exec("UPDATE mqueue_records SET ts = ? WHERE topic = ? AND part = ? AND msg_offset = ?", ts, tp.Topic, tp.Part, o).Error)
	}
}

// offsetsIn 返回分区 tp 里还保留着的记录的 offset。
func offsetsIn(t *testing.T, c *conn, tp topicPartition) []int64 {
	t.Helper()
	var out []int64
	require.NoError(t, c.db.Raw("SELECT msg_offset FROM mqueue_records WHERE topic = ? AND part = ? ORDER BY msg_offset", tp.Topic, tp.Part).Scan(&out).Error)
	return out
}

func TestDeleteExpired(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, time.Hour)
		tp := topicPartition{Topic: "orders", Part: 0}
		require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 5)))
		ageRecords(t, c, tp, []int64{0, 1, 2}, 2*time.Hour)
		c.cleanup(t.Context())
		assert.Equal(t, []int64{3, 4}, offsetsIn(t, c, tp), "expired messages are deleted, the rest are kept")

		lags, err := c.Lag(t.Context(), "nobody", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, int64(2), lags[0].Lag, "lag counts from the oldest kept message")
		out, err := c.Read(t.Context(), "orders", 0, 0, 10)
		require.NoError(t, err)
		require.Len(t, out, 2)
		assert.Equal(t, int64(3), out[0].Offset, "reading before the oldest kept message starts there")

		// 一个提交过的位置落在删掉的范围里时，积压从还保留着的最早一条算
		require.NoError(t, c.CommitOffset(t.Context(), "g", "orders", 0, 1))
		lags, err = c.Lag(t.Context(), "g", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: 0, Committed: 1, Lag: 2}, lags[0])

		// earliest 从还保留着的最早一条开始
		n, err := c.InitOffsets(t.Context(), "fresh", []string{"orders"}, mqueue.OffsetEarliest)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		lags, err = c.Lag(t.Context(), "fresh", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, int64(3), lags[0].Committed)
	})
}

func TestDeleteExpiredKeepsForever(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	tp := topicPartition{Topic: "orders", Part: 0}
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 2)))
	ageRecords(t, c, tp, []int64{0, 1}, 10000*time.Hour)
	c.cleanup(t.Context())
	assert.Equal(t, []int64{0, 1}, offsetsIn(t, c, tp), "retention 0 keeps messages forever")
}

func TestDeleteExpiredInBatches(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, time.Hour)
	tp := topicPartition{Topic: "orders", Part: 0}
	n := 2*cleanupBatch + 10
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", n)))
	all := make([]int64, n)
	for i := range all {
		all[i] = int64(i)
	}
	ageRecords(t, c, tp, all[:n-1], 2*time.Hour)
	c.cleanup(t.Context())
	assert.Equal(t, []int64{int64(n - 1)}, offsetsIn(t, c, tp), "more than one batch is deleted")

	// 和 Kafka 按段删除一样只从分区前面删：一段里一条都没过期时停止，后面的旧消息等前面的过期了再删
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", cleanupBatch)))
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 1)))
	last := int64(n + cleanupBatch)
	ageRecords(t, c, tp, []int64{last}, 2*time.Hour)
	c.cleanup(t.Context())
	assert.EqualValues(t, cleanupBatch+2, count(t, c, "SELECT COUNT(*) FROM mqueue_records"), "an old message behind a batch of kept messages waits")
}

// consume 在后台以消费组 group 的一个成员运行 Consume，订阅 orders；fn 每拿到一个分区就把 Claim 发到返回的通道，然后等 ctx 结束。
// 返回的 stop 取消 Consume 并等它返回。
func consume(t *testing.T, c *conn, group string, session time.Duration) (<-chan mqueue.Claim, func() error) {
	claims := make(chan mqueue.Claim, 16)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- c.Consume(ctx, mqueue.ConsumeOptions{
			GroupID: group, Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest, SessionTimeout: session,
		}, func(ctx context.Context, cl mqueue.Claim) error {
			claims <- cl
			<-ctx.Done()
			return nil
		})
	}()
	stopped := false
	stop := func() error {
		if stopped {
			return nil
		}
		stopped = true
		cancel()
		return <-done
	}
	t.Cleanup(func() { _ = stop() })
	return claims, stop
}

// nextClaim 等 claims 收到一个分区。
func nextClaim(t *testing.T, claims <-chan mqueue.Claim) mqueue.Claim {
	t.Helper()
	select {
	case cl := <-claims:
		return cl
	case <-time.After(5 * time.Second):
		require.FailNow(t, "partition not claimed")
		return nil
	}
}

// count 返回 query 查到的行数。
func count(t *testing.T, c *conn, query string, args ...any) int64 {
	t.Helper()
	var n int64
	require.NoError(t, c.db.Raw(query, args...).Scan(&n).Error)
	return n
}

func TestCleanupWhileConsuming(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1, "orders.dlq": 1}, time.Hour)
	c.cleanupInterval = 50 * time.Millisecond
	require.NoError(t, c.Send(t.Context(), "default", append(recordsOf("orders", "", 2), recordsOf("orders.dlq", "", 2)...)))
	ageRecords(t, c, topicPartition{Topic: "orders", Part: 0}, []int64{0, 1}, 2*time.Hour)
	ageRecords(t, c, topicPartition{Topic: "orders.dlq", Part: 0}, []int64{0}, 2*time.Hour)
	time.Sleep(100 * time.Millisecond)
	assert.EqualValues(t, 4, count(t, c, "SELECT COUNT(*) FROM mqueue_records"), "nothing is deleted while no consumer runs")

	_, stop := consume(t, c, "g", time.Second)
	assert.Eventually(t, func() bool { return count(t, c, "SELECT COUNT(*) FROM mqueue_records") == 1 }, 5*time.Second, 20*time.Millisecond,
		"a running consumer deletes expired messages of every declared topic, including ones it does not subscribe to")
	require.NoError(t, stop())
}

func TestConsumeReadsNewMessages(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		env := db.newEnv(t, true)
		c := connOn(t, env, map[string]int{"orders": 1}, 0)
		claims, stop := consume(t, c, "g", 3*time.Second)
		cl := nextClaim(t, claims)
		assert.Equal(t, "orders", cl.Topic())
		assert.Equal(t, 0, cl.Partition())

		// 另一个连接（别的进程）发送的消息不通知这个连接，靠轮询发现
		other := connOn(t, env, map[string]int{"orders": 1}, 0)
		go func() {
			time.Sleep(100 * time.Millisecond)
			assert.NoError(t, other.Send(context.Background(), "default", recordsOf("orders", "", 1)))
		}()
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		r, err := cl.Next(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(0), r.Offset)

		require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 1)))
		r, err = cl.Next(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(1), r.Offset)

		// ctx 已结束时返回 ctx.Err()，不取出已缓冲的记录
		require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 2)))
		r, err = cl.Next(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(2), r.Offset)
		canceled, cancelNext := context.WithCancel(t.Context())
		cancelNext()
		_, err = cl.Next(canceled)
		assert.ErrorIs(t, err, context.Canceled)
		r, err = cl.Next(ctx)
		require.NoError(t, err)
		assert.Equal(t, int64(3), r.Offset, "the buffered record is still there")

		require.NoError(t, cl.Commit(t.Context(), 4))
		assert.EqualValues(t, 4, count(t, c, "SELECT next_offset FROM mqueue_offsets WHERE group_id = 'g'"))
		require.NoError(t, stop())
		assert.Zero(t, count(t, c, "SELECT COUNT(*) FROM mqueue_claims"), "locks released on stop")
		assert.Zero(t, count(t, c, "SELECT COUNT(*) FROM mqueue_members"), "member removed on stop")
	})
}

func TestTakeOverExpiredLock(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		// 一个已经挂掉的成员还在成员表里，也还持有分区锁，600ms 后过期
		expires := c.clock.now().Add(600 * time.Millisecond)
		require.NoError(t, c.db.Exec("INSERT INTO mqueue_members (group_id, member_id, client, topics, expires_at) VALUES ('g', 'dead', 'x', 'orders', ?)",
			expires.UnixMilli()).Error)
		require.NoError(t, c.db.Exec("INSERT INTO mqueue_claims (group_id, topic, part, member_id, expires_at) VALUES ('g', 'orders', 0, 'dead', ?)",
			expires.UnixMilli()).Error)

		claims, stop := consume(t, c, "g", 600*time.Millisecond)
		nextClaim(t, claims)
		assert.False(t, c.clock.now().Before(expires), "partition taken before the dead member expired")
		// 过期成员的行在下一次续期时删除，可能比拿到分区锁晚一点
		assert.Eventually(t, func() bool {
			return count(t, c, "SELECT COUNT(*) FROM mqueue_members WHERE member_id = 'dead'") == 0
		}, time.Second, 20*time.Millisecond, "the expired member is removed")
		require.NoError(t, stop())
	})
}

// noClaim 检查 claims 在 d 之内没有收到分区。
func noClaim(t *testing.T, claims <-chan mqueue.Claim, d time.Duration, msg string) {
	t.Helper()
	select {
	case cl := <-claims:
		t.Errorf("%s: got partition %d", msg, cl.Partition())
	case <-time.After(d):
	}
}

// holders 返回消费组 g 的分区锁：分区号 → 成员 ID。
func holders(t *testing.T, c *conn) map[int]string {
	t.Helper()
	var rows []struct {
		Part     int
		MemberID string
	}
	require.NoError(t, c.db.Raw("SELECT part, member_id FROM mqueue_claims WHERE group_id = 'g'").Scan(&rows).Error)
	out := make(map[int]string, len(rows))
	for _, r := range rows {
		out[r.Part] = r.MemberID
	}
	return out
}

func TestTwoMembersShareTheGroup(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 3}, 0)
		claims1, stop1 := consume(t, c, "g", 600*time.Millisecond)
		for range 3 {
			nextClaim(t, claims1)
		}
		claims2, stop2 := consume(t, c, "g", 600*time.Millisecond)
		// 粘性分配：第一个成员留下 0、1，只把排在最后的 2 交给新成员
		assert.Equal(t, 2, nextClaim(t, claims2).Partition())
		noClaim(t, claims2, time.Second, "the second member gets one partition")
		noClaim(t, claims1, 100*time.Millisecond, "the first member keeps its other partitions without restarting them")
		got := holders(t, c)
		assert.Len(t, got, 3, "every partition is held")
		assert.Equal(t, got[0], got[1])
		assert.NotEqual(t, got[0], got[2])

		// 一个成员停了，它的分区交给剩下的
		require.NoError(t, stop1())
		seen := map[int]bool{}
		for range 2 {
			seen[nextClaim(t, claims2).Partition()] = true
		}
		assert.Equal(t, map[int]bool{0: true, 1: true}, seen)
		require.NoError(t, stop2())
	})
}

func TestMembershipChangesNoticedQuickly(t *testing.T) {
	// session_timeout 30 秒，续期间隔是 10 秒；成员变化每秒看一次，不用等续期
	const session = 30 * time.Second
	eachDB(t, func(t *testing.T, db testDB) {
		t.Run("join and leave", func(t *testing.T) {
			c := newConn(t, db, map[string]int{"orders": 2}, 0)
			claims1, stop1 := consume(t, c, "g", session)
			nextClaim(t, claims1)
			nextClaim(t, claims1)
			claims2, stop2 := consume(t, c, "g", session)
			assert.Equal(t, 1, nextClaim(t, claims2).Partition(), "a new member gets its share long before the next renewal")
			require.NoError(t, stop2())
			assert.Equal(t, 1, nextClaim(t, claims1).Partition(), "a member that left is noticed long before the next renewal")
			require.NoError(t, stop1())
		})

		t.Run("expired member", func(t *testing.T) {
			c := newConn(t, db, map[string]int{"orders": 1}, 0)
			// 一个已经挂掉的成员还在成员表里，也还持有分区锁，600ms 后过期
			expires := c.clock.now().Add(600 * time.Millisecond)
			require.NoError(t, c.db.Exec("INSERT INTO mqueue_members (group_id, member_id, client, topics, expires_at) VALUES ('g', 'dead', 'x', 'orders', ?)",
				expires.UnixMilli()).Error)
			require.NoError(t, c.db.Exec("INSERT INTO mqueue_claims (group_id, topic, part, member_id, expires_at) VALUES ('g', 'orders', 0, 'dead', ?)",
				expires.UnixMilli()).Error)
			claims, stop := consume(t, c, "g", session)
			nextClaim(t, claims)
			assert.False(t, c.clock.now().Before(expires), "partition taken before the dead member expired")
			require.NoError(t, stop())
		})
	})
}

func TestRevokeTimeout(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 2}, 0)
		logs := &logRecorder{}
		c.logger = slog.New(logs)
		unblock := make(chan struct{})
		// run 在后台以消费组 g 的成员运行 Consume；fn 把 Claim 发到返回的通道，ctx 结束后不理会，等 unblock 关闭才返回
		run := func() (<-chan mqueue.Claim, func()) {
			claims := make(chan mqueue.Claim, 4)
			ctx, cancel := context.WithCancel(mlog.WithAttrs(t.Context(), slog.String("group_id", "g"))) // mqueue 也这样带上
			done := make(chan error, 1)
			go func() {
				done <- c.Consume(ctx, mqueue.ConsumeOptions{
					GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest,
					SessionTimeout: 600 * time.Millisecond, RebalanceTimeout: 300 * time.Millisecond,
				}, func(ctx context.Context, cl mqueue.Claim) error {
					claims <- cl
					<-ctx.Done()
					<-unblock
					return nil
				})
			}()
			return claims, func() {
				cancel()
				assert.NoError(t, <-done)
			}
		}
		claims1, stop1 := run()
		held := map[int]mqueue.Claim{}
		for range 2 {
			cl := nextClaim(t, claims1)
			held[cl.Partition()] = cl
		}
		claims2, stop2 := run()
		// 第一个成员交出 1，处理函数一直不返回；过了 rebalance timeout 放掉锁，第二个成员开始处理
		revoked := time.Now()
		assert.Equal(t, 1, nextClaim(t, claims2).Partition())
		assert.GreaterOrEqual(t, time.Since(revoked), 300*time.Millisecond, "the lock is kept for the rebalance timeout")
		assert.EqualError(t, held[1].Commit(t.Context(), 1), "partition orders/1 is no longer held by this member",
			"the handler that overran cannot commit")
		assert.NoError(t, held[0].Commit(t.Context(), 1), "the partition that was not revoked is still held")

		close(unblock)
		stop2()
		stop1()

		assert.Contains(t, logs.text(), "INFO consumer group rebalanced")
		assert.Contains(t, logs.text(), "ERROR partition released after rebalance timeout, handler still running")
		for line := range strings.Lines(logs.text()) {
			assert.Equal(t, 1, strings.Count(line, "group_id="), "group_id is logged once: %s", line)
		}
	})
}

func TestCommitFencedAfterLockLost(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		claims, stop := consume(t, c, "g", 3*time.Second)
		defer func() { assert.NoError(t, stop()) }()
		cl := nextClaim(t, claims)
		require.NoError(t, cl.Commit(t.Context(), 5))
		assert.EqualValues(t, 5, count(t, c, "SELECT next_offset FROM mqueue_offsets WHERE group_id = 'g'"), "commit stores the next offset")

		// 模拟锁过期后被别的成员拿走，别人的锁 300ms 后过期
		lost := c.clock.now().Add(300 * time.Millisecond)
		require.NoError(t, c.db.Exec("UPDATE mqueue_claims SET member_id = 'other', expires_at = ? WHERE group_id = 'g'", lost.UnixMilli()).Error)
		assert.EqualError(t, cl.Commit(t.Context(), 6), "partition orders/0 is no longer held by this member")
		assert.EqualValues(t, 5, count(t, c, "SELECT next_offset FROM mqueue_offsets WHERE group_id = 'g'"), "a fenced commit is not stored")

		// 心跳发现锁丢了，停止这个分区；别人的锁过期后重新拿到
		nextClaim(t, claims)
		assert.False(t, c.clock.now().Before(lost), "partition claimed again before the other lock expired")
	})
}

func TestRejoinAfterExpired(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		claims, stop := consume(t, c, "g", 600*time.Millisecond)
		defer func() { assert.NoError(t, stop()) }()
		nextClaim(t, claims)
		// 别的成员以为它过期了，删掉了它的成员行
		require.NoError(t, c.db.Exec("DELETE FROM mqueue_members WHERE group_id = 'g'").Error)
		assert.Eventually(t, func() bool { return count(t, c, "SELECT COUNT(*) FROM mqueue_members WHERE group_id = 'g'") == 1 },
			3*time.Second, 20*time.Millisecond, "member rejoins")
		select {
		case <-claims:
			t.Fatal("partition restarted although the lock was still held")
		case <-time.After(300 * time.Millisecond):
		}
	})
}

func TestConsumeMissingTopic(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	err := c.Consume(t.Context(), mqueue.ConsumeOptions{
		GroupID: "g", Topics: []string{"refunds"}, AutoOffsetReset: mqueue.OffsetEarliest, SessionTimeout: time.Second,
	}, func(context.Context, mqueue.Claim) error { return nil })
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
}

func TestConsumeFnError(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 2}, 0)
	boom := errors.New("boom")
	err := c.Consume(t.Context(), mqueue.ConsumeOptions{
		GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest, SessionTimeout: time.Second,
	}, func(context.Context, mqueue.Claim) error { return boom })
	assert.ErrorIs(t, err, boom)
	assert.Zero(t, count(t, c, "SELECT COUNT(*) FROM mqueue_claims"), "locks released")
	assert.Zero(t, count(t, c, "SELECT COUNT(*) FROM mqueue_members"), "member removed")
}

// ownersOf 把 assign 的结果转成分区 → 成员，当作下一次计算时分区锁的主人。
func ownersOf(assignment map[string][]topicPartition) map[topicPartition]string {
	out := make(map[topicPartition]string)
	for id, tps := range assignment {
		for _, tp := range tps {
			out[tp] = id
		}
	}
	return out
}

// orders 返回 orders 的这些分区。
func orders(parts ...int) []topicPartition {
	out := make([]topicPartition, len(parts))
	for i, p := range parts {
		out[i] = topicPartition{Topic: "orders", Part: p}
	}
	return out
}

func TestAssign(t *testing.T) {
	both := []memberTopics{{ID: "b", Topics: []string{"orders"}}, {ID: "a", Topics: []string{"orders", "refunds"}}}
	three := []memberTopics{{ID: "a", Topics: []string{"orders"}}, {ID: "b", Topics: []string{"orders"}}, {ID: "c", Topics: []string{"orders"}}}
	tests := []struct {
		name       string
		members    []memberTopics
		partitions map[string]int
		owners     map[topicPartition]string
		want       map[string][]topicPartition
	}{
		{
			name: "no owners", members: both, partitions: map[string]int{"orders": 3, "refunds": 2},
			want: map[string][]topicPartition{
				"a": {{"orders", 0}, {"refunds", 0}, {"refunds", 1}},
				"b": {{"orders", 1}, {"orders", 2}},
			},
		},
		{
			name: "a new member takes only what balancing needs", members: three, partitions: map[string]int{"orders": 6},
			owners: ownersOf(map[string][]topicPartition{"a": orders(0, 1, 2), "b": orders(3, 4, 5)}),
			want:   map[string][]topicPartition{"a": orders(0, 1), "b": orders(3, 4), "c": orders(2, 5)},
		},
		{
			name: "the partitions of a member that left go to the others", members: three[:2], partitions: map[string]int{"orders": 6},
			owners: ownersOf(map[string][]topicPartition{"a": orders(0, 1), "b": orders(3, 4), "c": orders(2, 5)}),
			want:   map[string][]topicPartition{"a": orders(0, 1, 2), "b": orders(3, 4, 5)},
		},
		{
			name: "owners that are gone or no longer subscribe", members: both, partitions: map[string]int{"orders": 1, "refunds": 1},
			owners: map[topicPartition]string{{"orders", 0}: "x", {"refunds", 0}: "b"},
			want:   map[string][]topicPartition{"a": {{"refunds", 0}}, "b": {{"orders", 0}}},
		},
		{name: "no members", partitions: map[string]int{"orders": 1}, want: map[string][]topicPartition{}},
		{name: "missing topic", members: []memberTopics{{ID: "a", Topics: []string{"missing"}}}, want: map[string][]topicPartition{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := assign(tt.members, tt.partitions, tt.owners)
			assert.Equal(t, tt.want, got)
			reversed := slices.Clone(tt.members)
			slices.Reverse(reversed)
			assert.Equal(t, got, assign(reversed, tt.partitions, tt.owners), "the order of the members does not matter")
			assert.Equal(t, got, assign(tt.members, tt.partitions, ownersOf(got)), "an assignment in place stays as it is")
		})
	}

	t.Run("balanced", func(t *testing.T) {
		members := make([]memberTopics, 7)
		for i := range members {
			members[i] = memberTopics{ID: string(rune('a' + i)), Topics: []string{"orders"}}
		}
		owners := ownersOf(map[string][]topicPartition{"a": orders(0, 1, 2, 3, 4, 5, 6, 7, 8, 9), "b": orders(10, 11, 12)})
		got := assign(members, map[string]int{"orders": 20}, owners)
		moved := 0
		for id, tps := range got {
			assert.Contains(t, []int{2, 3}, len(tps), "member %s", id)
			for _, tp := range tps {
				if owner, ok := owners[tp]; ok && owner != id {
					moved++
				}
			}
		}
		assert.Equal(t, 7, moved, "a keeps 3 of its 10 partitions, b keeps all of its 3")
	})
}

func TestPrintedSQL(t *testing.T) {
	db := testDBs[0]
	c, err := open(db.newEnv(t, true), mqueue.TopicSpec{Name: "orders", Partitions: 2}, mqueue.TopicSpec{Name: "orders.dlq", Partitions: 1})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	run := func(stmts []string) {
		t.Helper()
		for _, s := range stmts {
			require.NoError(t, c.db.Exec(s).Error, s)
		}
	}

	topicSQL, err := c.CreateTopicSQL(mqueue.TopicSpec{Name: "orders", Partitions: 2})
	require.NoError(t, err)
	require.Len(t, topicSQL, 1)
	run(topicSQL)
	run(topicSQL) // 可以重复执行
	moreSQL, err := c.CreateTopicSQL(mqueue.TopicSpec{Name: "orders", Partitions: 5})
	require.NoError(t, err)
	run(moreSQL)
	sts, err := c.Topics(t.Context(), []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, 2, sts[0].Partitions, "an existing topic is left as it is")

	// 位置在执行的那一刻才算：打印之后才发送的消息，latest 也从它们后面开始
	early, err := c.InitOffsetsSQL("early", []string{"orders"}, mqueue.OffsetEarliest)
	require.NoError(t, err)
	late, err := c.InitOffsetsSQL("late", []string{"orders"}, mqueue.OffsetLatest)
	require.NoError(t, err)
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "k", 3)))
	p := mqueue.KeyPartition("k", 2)
	run(early)
	run(late)
	run(late)
	lags, err := c.Lag(t.Context(), "early", []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: p, Committed: 0, Lag: 3}, lags[p])
	lags, err = c.Lag(t.Context(), "late", []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, mqueue.PartitionLag{Topic: "orders", Partition: p, Committed: 3, Lag: 0}, lags[p])

	// 已经有位置的分区不动
	require.NoError(t, c.CommitOffset(t.Context(), "early", "orders", p, 2))
	run(early)
	lags, err = c.Lag(t.Context(), "early", []string{"orders"})
	require.NoError(t, err)
	assert.Equal(t, int64(2), lags[p].Committed)

	_, err = c.CreateTopicSQL(mqueue.TopicSpec{Name: "it's", Partitions: 1})
	assert.Error(t, err, "names are checked before they go into the sql")
	_, err = c.CreateTopicSQL(mqueue.TopicSpec{Name: "orders", Partitions: 0})
	assert.EqualError(t, err, "topic orders: partitions must be at least 1")
	_, err = c.InitOffsetsSQL("g", []string{"orders"}, "newest")
	assert.EqualError(t, err, `invalid offset reset "newest"`)
}

func TestPrintedSQLDialects(t *testing.T) {
	spec := mqueue.TopicSpec{Name: "order.created", Partitions: 2}
	cases := map[dialect][]string{
		sqlite:    {"SELECT 'order.created', n.part, 0 FROM (SELECT 0 AS part UNION ALL SELECT 1 AS part) n WHERE NOT EXISTS"},
		mysql:     {"SELECT 'order.created', n.part, 0 FROM (SELECT 0 AS part UNION ALL SELECT 1 AS part) n"},
		postgres:  {"WHERE p.topic = 'order.created')"},
		sqlserver: {"SELECT N'order.created', n.part, 0", "WHERE p.topic = N'order.created')"},
		oracle:    {"SELECT 0 AS part FROM DUAL UNION ALL SELECT 1 AS part FROM DUAL"},
	}
	for d, wants := range cases {
		t.Run(string(d), func(t *testing.T) {
			c := &conn{dialect: d}
			stmts, err := c.CreateTopicSQL(spec)
			require.NoError(t, err)
			require.Len(t, stmts, 1)
			for _, w := range wants {
				assert.Contains(t, stmts[0], w)
			}
			assert.NotContains(t, stmts[0], ";", "the caller adds the semicolon")
			stmts, err = c.InitOffsetsSQL("order.inventory", []string{"order.created"}, mqueue.OffsetEarliest)
			require.NoError(t, err)
			assert.Contains(t, stmts[0], "INSERT INTO mqueue_offsets (group_id, topic, part, next_offset)")
			assert.Contains(t, stmts[0], "COALESCE((SELECT MIN(r.msg_offset)")
			stmts, err = c.InitOffsetsSQL("order.inventory", []string{"order.created"}, mqueue.OffsetLatest)
			require.NoError(t, err)
			assert.NotContains(t, stmts[0], "MIN(")
		})
	}
}
