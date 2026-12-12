package database

import (
	"context"
	"log/slog"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 mdb 的 sqlite 驱动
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
	dbm, err := mdb.New(mdb.Config{"queue": {"default": {Driver: db.name, DSN: dsn}}})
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
	name := "queue/000001_20261212_create_mqueue_tables." + Module + "." + db.name + ".sql"
	m := mmigrate.New(dbm, fstest.MapFS{name: {Data: []byte(schema)}}, mmigrate.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, m.Up(t.Context(), mmigrate.Filter{}), "migrate")
}

// testOptions 是测试用的连接参数：轮询和心跳都很快，让测试跑得快。
func testOptions() map[string]any {
	return map[string]any{"group": "queue", "poll_interval": "20ms", "heartbeat_interval": "50ms"}
}

// TestConformance 在每种数据库上跑 mqueue 的一致性测试，每个用例一个新库。
func TestConformance(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		mqueuetest.Run(t, mqueuetest.Backend{
			Driver:  Name,
			Options: func(*testing.T) map[string]any { return testOptions() },
			Env:     func(t *testing.T) mqueue.Env { return db.newEnv(t, true) },
		})
	})
}

// newConn 在 db 的一个新库上打开一个连接，topics 是 topic 名 → 分区数，都已经建好，时钟已经测过。
func newConn(t *testing.T, db testDB, topics map[string]int, retention time.Duration) *conn {
	t.Helper()
	var specs []mqueue.TopicSpec
	for name, p := range topics {
		specs = append(specs, mqueue.TopicSpec{Name: name, Partitions: p, Retention: retention})
	}
	c, err := open(mqueue.DriverConfig{
		Name:    "default",
		Options: testOptions(),
		Topics:  specs,
		Env:     db.newEnv(t, true),
		Logger:  slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err)
	require.NoError(t, c.CreateTopics(t.Context(), specs))
	require.NoError(t, c.(*conn).clock.sync(t.Context(), c.(*conn).db))
	return c.(*conn)
}

func TestOpenErrors(t *testing.T) {
	cases := []struct {
		name    string
		options map[string]any
		env     func(t *testing.T) mqueue.Env
		want    string
	}{
		{"missing group", map[string]any{}, func(t *testing.T) mqueue.Env { return sqliteEnv(t, sqliteParams) }, "group is required"},
		{"zero poll interval", map[string]any{"group": "queue", "poll_interval": "0s"},
			func(t *testing.T) mqueue.Env { return sqliteEnv(t, sqliteParams) }, "poll_interval must be positive"},
		{"unknown option", map[string]any{"group": "queue", "nope": 1},
			func(t *testing.T) mqueue.Env { return sqliteEnv(t, sqliteParams) }, "nope"},
		{"no database", map[string]any{"group": "queue"}, func(*testing.T) mqueue.Env { return mqueue.Env{} }, "Env.DB is nil"},
		{"unknown group", map[string]any{"group": "other"},
			func(t *testing.T) mqueue.Env { return sqliteEnv(t, sqliteParams) }, "group not found"},
		{"not wal", map[string]any{"group": "queue"},
			func(t *testing.T) mqueue.Env { return sqliteEnv(t, "?_busy_timeout=5000&_synchronous=FULL") },
			"database queue.default: sqlite journal mode is delete, the queue needs wal: add _journal_mode=WAL to the dsn"},
		{"no busy timeout", map[string]any{"group": "queue"},
			func(t *testing.T) mqueue.Env {
				return sqliteEnv(t, "?_journal_mode=WAL&_busy_timeout=0&_synchronous=FULL")
			},
			"add _busy_timeout=5000 to the dsn"},
		{"synchronous normal", map[string]any{"group": "queue"},
			func(t *testing.T) mqueue.Env {
				return sqliteEnv(t, "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=NORMAL")
			},
			"sqlite synchronous is 1, the queue needs FULL (2) or EXTRA (3): add _synchronous=FULL to the dsn"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := open(mqueue.DriverConfig{Name: "default", Options: c.options, Env: c.env(t), Logger: slog.New(slog.DiscardHandler)})
			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestMissingTables(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c, err := open(mqueue.DriverConfig{
			Name: "default", Options: testOptions(), Env: db.newEnv(t, false), Logger: slog.New(slog.DiscardHandler),
		})
		require.NoError(t, err)
		_, err = c.Topics(t.Context(), []string{"orders"})
		assert.EqualError(t, err, "table mqueue_partitions does not exist, add a migration with the SQL of database.Schema to database group queue and run migrate up")
		assert.ErrorContains(t, c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: "orders", Partitions: 1}}), "migrate up")
	})
}

func TestCreateTopics(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 3}, 0)
		// 已经存在的 topic 不改，分区数不一致由 CheckTopics 报告
		require.NoError(t, c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: "orders", Partitions: 5}, {Name: "refunds", Partitions: 2}}))
		sts, err := c.Topics(t.Context(), []string{"orders", "refunds", "missing"})
		require.NoError(t, err)
		assert.Equal(t, []mqueue.TopicStatus{
			{Name: "orders", Exists: true, Partitions: 3},
			{Name: "refunds", Exists: true, Partitions: 2},
			{Name: "missing"},
		}, sts)
	})
}

// read 用一个新消费组从头读 topic 的分区 0，读到 n 条为止。
func read(t *testing.T, c *conn, topic string, n int) []mqueue.Record {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	m := &member{c: c, group: "reader", heartbeat: 50 * time.Millisecond}
	cl, err := m.newClaim(ctx, topicPartition{Topic: topic, Part: 0})
	require.NoError(t, err)
	c.watch.start()
	defer c.watch.stop()
	var out []mqueue.Record
	for len(out) < n {
		r, err := cl.Next(ctx)
		require.NoError(t, err, "read record %d", len(out))
		out = append(out, r)
	}
	return out
}

func TestPublishRoundTrip(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		ts := time.Date(2026, 12, 12, 10, 0, 0, 123456789, time.UTC)
		in := []mqueue.Record{
			{Topic: "orders", Key: "k", Value: []byte("v"), Headers: []mqueue.Header{{Key: "a", Value: []byte("1")}, {Key: "a", Value: nil}}, Time: ts},
			{Topic: "orders", Time: ts}, // 没有 key、没有内容、没有 header
		}
		for i := range 250 { // 超过一条 INSERT 的条数
			in = append(in, mqueue.Record{Topic: "orders", Value: []byte(strconv.Itoa(i)), Time: ts})
		}
		require.NoError(t, c.Publish(t.Context(), in))
		for i, r := range in {
			require.Equal(t, strconv.Itoa(i), r.Position, "Publish fills the position of record %d", i)
		}

		out := read(t, c, "orders", len(in))
		assert.Equal(t, "0", out[0].Position)
		assert.Equal(t, "k", out[0].Key)
		assert.Equal(t, "v", string(out[0].Value))
		assert.Equal(t, []mqueue.Header{{Key: "a", Value: []byte("1")}, {Key: "a", Value: nil}}, out[0].Headers)
		assert.True(t, ts.Equal(out[0].Time), "time keeps nanoseconds")
		assert.Equal(t, "", out[1].Key)
		assert.Nil(t, out[1].Value)
		assert.Nil(t, out[1].Headers)
		for i, r := range out {
			assert.Equal(t, strconv.Itoa(i), r.Position, "positions are consecutive")
		}
		assert.Equal(t, "249", string(out[len(out)-1].Value))
	})
}

func TestPublishIsAtomic(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 2}, 0)
		err := c.Publish(t.Context(), []mqueue.Record{
			{Topic: "orders", Partition: 0, Value: []byte("a"), Time: time.Now()},
			{Topic: "orders", Partition: 5, Value: []byte("b"), Time: time.Now()},
		})
		assert.EqualError(t, err, "topic orders partition 5 does not exist")
		var n int64
		require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_records").Scan(&n).Error)
		assert.Zero(t, n, "nothing written")
		var next int64
		require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = 'orders' AND part = 0").Scan(&next).Error)
		assert.Zero(t, next, "sequence rolled back")
	})
}

func TestLagWithoutCommit(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 2}, 0)
		require.NoError(t, c.Publish(t.Context(), []mqueue.Record{
			{Topic: "orders", Partition: 1, Time: time.Now()},
			{Topic: "orders", Partition: 1, Time: time.Now()},
		}))
		lags, err := c.Lag(t.Context(), "nobody", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, []mqueue.PartitionLag{
			{Topic: "orders", Partition: 0},
			{Topic: "orders", Partition: 1, Lag: 2},
		}, lags)
	})
}

func TestDeleteExpired(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, time.Hour)
		old, now := time.Now().Add(-2*time.Hour), time.Now()
		var recs []mqueue.Record
		for _, ts := range []time.Time{old, old, old, now, old} {
			recs = append(recs, mqueue.Record{Topic: "orders", Time: ts})
		}
		require.NoError(t, c.Publish(t.Context(), recs))
		c.cleanup(t.Context())

		var seqs []int64
		require.NoError(t, c.db.Raw("SELECT seq FROM mqueue_records ORDER BY seq").Scan(&seqs).Error)
		assert.Equal(t, []int64{3}, seqs, "expired messages are deleted, the rest are kept")
		lags, err := c.Lag(t.Context(), "nobody", []string{"orders"})
		require.NoError(t, err)
		assert.Equal(t, int64(2), lags[0].Lag, "lag starts from the oldest kept message")

		// 一段里都没过期时停止：没过期的消息后面隔了一整段的旧消息不删
		var later []mqueue.Record
		for range cleanupBatch {
			later = append(later, mqueue.Record{Topic: "orders", Time: now})
		}
		later = append(later, mqueue.Record{Topic: "orders", Time: old})
		require.NoError(t, c.Publish(t.Context(), later))
		c.cleanup(t.Context())
		var n int64
		require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_records").Scan(&n).Error)
		assert.Equal(t, int64(cleanupBatch+2), n, "an old message behind a batch of kept messages waits")
	})
}

// consume 在后台运行 Consume，fn 每拿到一个分区就把 Claim 发到返回的通道，然后等 ctx 结束。
// 返回的 stop 取消 Consume 并等它返回。
func consume(t *testing.T, c *conn, group string, session time.Duration) (<-chan mqueue.Claim, func() error) {
	claims := make(chan mqueue.Claim, 16)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() {
		done <- c.Consume(ctx, mqueue.ConsumeOptions{Group: group, Topics: []string{"orders"}, Start: mqueue.StartEarliest, SessionTimeout: session},
			func(ctx context.Context, cl mqueue.Claim) error {
				claims <- cl
				<-ctx.Done()
				return nil
			})
	}()
	return claims, func() error { cancel(); return <-done }
}

func TestTakeOverExpiredLock(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		// 一个已经挂掉的成员还持有分区锁，400ms 后过期
		expires := c.clock.now().Add(400 * time.Millisecond)
		require.NoError(t, c.db.Exec("INSERT INTO mqueue_claims (group_id, topic, part, member_id, expires_at) VALUES ('g', 'orders', 0, 'dead', ?)",
			expires.UnixMilli()).Error)

		claims, stop := consume(t, c, "g", 3*time.Second)
		select {
		case <-claims:
			assert.False(t, c.clock.now().Before(expires), "partition taken before the lock expired")
		case <-time.After(3 * time.Second):
			t.Fatal("partition not taken over after the lock expired")
		}
		require.NoError(t, stop())

		var n int64
		require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_claims").Scan(&n).Error)
		assert.Zero(t, n, "locks released on stop")
		require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_members").Scan(&n).Error)
		assert.Zero(t, n, "member removed on stop")
	})
}

func TestCommitFencedAfterLockLost(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		claims, stop := consume(t, c, "g", 3*time.Second)
		defer func() { assert.NoError(t, stop()) }()
		var cl mqueue.Claim
		select {
		case cl = <-claims:
		case <-time.After(3 * time.Second):
			t.Fatal("partition not claimed")
		}
		require.NoError(t, cl.Commit(t.Context(), "4"))
		var next int64
		require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_offsets WHERE group_id = 'g'").Scan(&next).Error)
		assert.Equal(t, int64(5), next, "commit stores the next position")

		// 模拟锁过期后被别的成员拿走，别人的锁 300ms 后过期
		lost := c.clock.now().Add(300 * time.Millisecond)
		require.NoError(t, c.db.Exec("UPDATE mqueue_claims SET member_id = 'other', expires_at = ? WHERE group_id = 'g'", lost.UnixMilli()).Error)
		assert.EqualError(t, cl.Commit(t.Context(), "5"), "partition orders/0 is no longer held by this member")
		require.NoError(t, c.db.Raw("SELECT next_seq FROM mqueue_offsets WHERE group_id = 'g'").Scan(&next).Error)
		assert.Equal(t, int64(5), next, "fenced commit is not stored")

		// 心跳发现锁丢了，停止这个分区；别人的锁过期后重新拿到
		select {
		case <-claims:
			assert.False(t, c.clock.now().Before(lost), "partition claimed again before the other lock expired")
		case <-time.After(3 * time.Second):
			t.Fatal("partition not claimed again after the lock was lost")
		}
	})
}

func TestRejoinAfterExpired(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		c := newConn(t, db, map[string]int{"orders": 1}, 0)
		claims, stop := consume(t, c, "g", 3*time.Second)
		defer func() { assert.NoError(t, stop()) }()
		select {
		case <-claims:
		case <-time.After(3 * time.Second):
			t.Fatal("partition not claimed")
		}
		// 别的成员以为它过期了，删掉了它的成员行
		require.NoError(t, c.db.Exec("DELETE FROM mqueue_members WHERE group_id = 'g'").Error)
		deadline := time.Now().Add(3 * time.Second)
		for {
			var n int64
			require.NoError(t, c.db.Raw("SELECT COUNT(*) FROM mqueue_members WHERE group_id = 'g'").Scan(&n).Error)
			if n == 1 {
				break
			}
			require.True(t, time.Now().Before(deadline), "member did not rejoin")
			time.Sleep(20 * time.Millisecond)
		}
		select {
		case <-claims:
			t.Fatal("partition restarted although the lock was still held")
		case <-time.After(200 * time.Millisecond):
		}
	})
}

func TestSchema(t *testing.T) {
	for _, d := range []string{"sqlite", "mysql", "postgres", "sqlserver", "oracle"} {
		s, err := Schema(d)
		require.NoError(t, err, d)
		assert.Contains(t, s, "CREATE TABLE mqueue_claims", d)
	}
	_, err := Schema("db2")
	assert.EqualError(t, err, "mqueue database driver does not support db2 yet, only "+supported)
}

func TestAssign(t *testing.T) {
	tp := func(topic string, part int) topicPartition { return topicPartition{Topic: topic, Part: part} }
	t.Run("same topics", func(t *testing.T) {
		got := assign([]memberTopics{{ID: "b", Topics: []string{"orders", "retry"}}, {ID: "a", Topics: []string{"orders", "retry"}}},
			map[string]int{"orders": 3, "retry": 2})
		assert.Equal(t, map[string][]topicPartition{
			"a": {tp("orders", 0), tp("orders", 2), tp("retry", 1)},
			"b": {tp("orders", 1), tp("retry", 0)},
		}, got)
	})
	t.Run("different topics", func(t *testing.T) {
		got := assign([]memberTopics{{ID: "a", Topics: []string{"orders"}}, {ID: "b", Topics: []string{"orders", "refunds"}}},
			map[string]int{"orders": 2, "refunds": 2})
		assert.Equal(t, map[string][]topicPartition{
			"a": {tp("orders", 0)},
			"b": {tp("orders", 1), tp("refunds", 0), tp("refunds", 1)},
		}, got, "refunds only goes to members subscribed to it")
	})
	t.Run("missing topic", func(t *testing.T) {
		got := assign([]memberTopics{{ID: "a", Topics: []string{"orders", "missing"}}}, map[string]int{"orders": 1})
		assert.Equal(t, map[string][]topicPartition{"a": {tp("orders", 0)}}, got)
	})
	t.Run("no members", func(t *testing.T) {
		assert.Empty(t, assign(nil, map[string]int{"orders": 1}))
	})
}

// TestTwoPools 模拟两个进程（两个连接池）同时读写同一个库：两个实例在同一个消费组里分摊分区，
// 多个 goroutine 同时发送，所有消息都能收到、发送不报错（SQLite 不报 database is locked），同一个 key 按发送的顺序处理。
func TestTwoPools(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		dsn := db.newDSN(t)
		envAt := func(migrate bool) mqueue.Env { return db.openEnv(t, dsn, migrate) }
		forever, zero, one := time.Duration(0), time.Duration(0), 1
		start, session, handle := mqueue.StartEarliest, 3*time.Second, 5*time.Second
		empty := ""
		cfg := mqueue.Config{
			Connections: map[string]mqueue.ConnectionConfig{"default": {Driver: Name, Options: testOptions()}},
			Topics:      map[string]mqueue.TopicConfig{"orders": {Connection: "default", Partitions: 4, Retention: &forever}},
			Consumers: map[string]mqueue.ConsumerConfig{
				mqueue.DefaultConsumer: {Start: &start, SessionTimeout: &session, HandleTimeout: &handle, Attempts: &one, Backoff: &zero, CommitInterval: &zero},
				"c":                    {DeadLetterTopic: &empty},
			},
		}
		var mu sync.Mutex
		last := make(map[string]int) // key → 处理过的最大序号
		seen := make(map[string]bool)
		outOfOrder := 0
		handler := func(_ context.Context, msg mqueue.Message) error {
			n, _ := strconv.Atoi(string(msg.Value))
			mu.Lock()
			defer mu.Unlock()
			id := msg.Key + "/" + string(msg.Value)
			if !seen[id] && n < last[msg.Key] {
				outOfOrder++
			}
			seen[id] = true
			last[msg.Key] = max(last[msg.Key], n)
			return nil
		}
		logger := mqueue.WithLogger(slog.New(slog.DiscardHandler))
		m1, err := mqueue.New(cfg, envAt(true), []mqueue.Consumer{{Name: "c", Topics: []string{"orders"}, Handler: handler}}, logger)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, m1.Close()) })
		m2, err := mqueue.New(cfg, envAt(false), []mqueue.Consumer{{Name: "c", Topics: []string{"orders"}, Handler: handler}}, logger)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, m2.Close()) })
		require.NoError(t, m1.CreateTopics(t.Context()))

		ctx, cancel := context.WithCancel(context.Background())
		var runs sync.WaitGroup
		for _, m := range []*mqueue.Manager{m1, m2} {
			runs.Go(func() { assert.NoError(t, m.Run(ctx)) })
		}
		defer func() { cancel(); runs.Wait() }()

		const senders, each = 6, 50
		var sends sync.WaitGroup
		for g := range senders {
			sends.Go(func() {
				topic := []*mqueue.Manager{m1, m2}[g%2].MustTopic("orders")
				for i := 1; i <= each; i++ {
					_, err := topic.Publish(t.Context(), mqueue.Message{Key: "k" + strconv.Itoa(g), Value: []byte(strconv.Itoa(i))})
					assert.NoError(t, err)
				}
			})
		}
		sends.Wait()
		deadline := time.Now().Add(20 * time.Second)
		for {
			mu.Lock()
			n := len(seen)
			mu.Unlock()
			if n == senders*each {
				break
			}
			require.True(t, time.Now().Before(deadline), "received %d of %d messages", n, senders*each)
			time.Sleep(20 * time.Millisecond)
		}
		mu.Lock()
		defer mu.Unlock()
		assert.Zero(t, outOfOrder, "messages with the same key are processed in order")
	})
}
