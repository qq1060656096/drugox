//go:build integration

package database

import (
	"bytes"
	"database/sql"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	_ "github.com/godror/godror" // 注册 database/sql 的 godror 驱动，建、删用户用
	"github.com/godror/godror/dsn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	mdboracle "github.com/qq1060656096/drugox/mdb/oracle" // 同时注册 mdb 的 oracle 驱动
	"github.com/qq1060656096/drugox/mqueue"
)

// oracleDB 在 DRUGOX_TEST_ORACLE_DSN 指向的 Oracle 上给每个测试建一个新 schema（不能登录的用户），测试结束时删除。
// mdb 的 oracle 驱动里库就是 schema，DSN 加上 CURRENT_SCHEMA 后，管理账号的连接把表建在这个 schema 里。
var oracleDB = testDB{name: "oracle", newDSN: func(t *testing.T) string {
	server, admin := oracleAdmin(t)
	out, err := mdboracle.Driver{}.DSNWithDatabase(server, oracleUser(t, admin, "NO AUTHENTICATION"))
	require.NoError(t, err)
	return out
}}

// 集成测试时驱动的测试也在 Oracle 上跑一遍。
func init() { testDBs = append(testDBs, oracleDB) }

// oracleAdmin 返回 DRUGOX_TEST_ORACLE_DSN 和用它打开的管理连接，测试结束时关闭。
func oracleAdmin(t *testing.T) (string, *sql.DB) {
	t.Helper()
	server := testutil.OracleDSN(t)
	admin, err := sql.Open("godror", server)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })
	return server, admin
}

// oracleUser 建一个随机名字的用户（也是 schema），auth 接在 CREATE USER 的用户名后面，如 NO AUTHENTICATION。
// 测试结束时连同它的表一起删除。返回用户名，不加引号，Oracle 存成大写。
func oracleUser(t *testing.T, admin *sql.DB, auth string) string {
	t.Helper()
	name := testutil.RandomName(t, "drugox_mqueue")
	_, err := admin.Exec("CREATE USER " + name + " " + auth + " QUOTA UNLIMITED ON USERS")
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec("DROP USER " + name + " CASCADE")
		assert.NoError(t, err)
	})
	return name
}

// oracleAlterSession 在 dsn 上加一个连接时执行的 ALTER SESSION SET key=value。
func oracleAlterSession(t *testing.T, s, key, value string) string {
	t.Helper()
	p, err := dsn.Parse(s)
	require.NoError(t, err)
	p.AlterSession = append(p.AlterSession, [2]string{key, value})
	return p.StringWithPassword()
}

func TestOracleCommitWaitNoWait(t *testing.T) {
	s := oracleAlterSession(t, oracleDB.newDSN(t), "COMMIT_WAIT", "NOWAIT")
	_, err := open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Env: oracleDB.openEnv(t, s, false), Logger: slog.New(slog.DiscardHandler),
	})
	assert.EqualError(t, err, "database queue.default: oracle commit_wait is nowait, the queue needs commits to wait for the redo log "+
		"so that a published message survives a crash: set COMMIT_WAIT to WAIT on the server and in the session")
}

// TestOracleAppUser 用一个普通的应用账号登录，表建在它自己的 schema 里：账号没有查 V$PARAMETER 的权限，
// 不检查 COMMIT_WAIT，照常收发。
func TestOracleAppUser(t *testing.T) {
	server, admin := oracleAdmin(t)
	password := testutil.RandomName(t, "Pw")
	name := oracleUser(t, admin, `IDENTIFIED BY "`+password+`"`)
	_, err := admin.Exec("GRANT CREATE SESSION, CREATE TABLE TO " + name)
	require.NoError(t, err)

	p, err := dsn.Parse(server)
	require.NoError(t, err)
	p.Username, p.Password = name, dsn.NewPassword(password)
	env := oracleDB.openEnv(t, p.StringWithPassword(), true)
	db, err := env.DB("queue", "default")
	require.NoError(t, err)
	var n int64
	err = db.Raw("SELECT COUNT(*) FROM v$parameter").Scan(&n).Error
	require.ErrorContains(t, err, "ORA-00942", "the app user cannot read v$parameter")

	spec := mqueue.TopicSpec{Name: "orders", Partitions: 1}
	c, err := open(mqueue.DriverConfig{
		Name: "default", Options: testOptions(), Topics: []mqueue.TopicSpec{spec}, Env: env, Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err, "commit_wait is not checked without the privilege")
	require.NoError(t, c.CreateTopics(t.Context(), []mqueue.TopicSpec{spec}))
	require.NoError(t, c.Publish(t.Context(), []mqueue.Record{{Topic: "orders", Key: "k", Value: []byte("v"), Time: time.Now()}}))
	out := read(t, c.(*conn), "orders", 1)
	assert.Equal(t, "v", string(out[0].Value))
}

// TestOracleLargeValues 超过 32 KiB 的 key、内容能写进 BLOB，一条 INSERT ALL 里写几条也可以；
// 长度为 0 的内容 Oracle 存成 NULL，读出来是没有内容。
func TestOracleLargeValues(t *testing.T) {
	c := newConn(t, oracleDB, map[string]int{"orders": 1}, 0)
	key := strings.Repeat("k", 40<<10)
	big := bytes.Repeat([]byte("0123456789"), 30<<10) // 300 KiB
	in := []mqueue.Record{
		{Topic: "orders", Key: key, Value: big, Time: time.Now()},
		{Topic: "orders", Value: big[:100<<10], Time: time.Now()},
		{Topic: "orders", Value: []byte{}, Time: time.Now()},
		{Topic: "orders", Value: make([]byte, 2<<20), Time: time.Now()}, // 一条超过 insertBytes，单独一条语句
	}
	require.NoError(t, c.Publish(t.Context(), in))
	out := read(t, c, "orders", len(in))
	assert.Equal(t, key, out[0].Key)
	assert.Equal(t, big, out[0].Value)
	assert.Equal(t, big[:100<<10], out[1].Value)
	assert.Nil(t, out[2].Value, "an empty value is stored as NULL")
	assert.Equal(t, in[3].Value, out[3].Value)
}

func TestOracleClock(t *testing.T) {
	c := newConn(t, oracleDB, map[string]int{"orders": 1}, 0)
	var micros int64
	require.NoError(t, c.db.Raw(oracle.timeSQL()).Scan(&micros).Error)
	assert.WithinDuration(t, time.Now(), time.UnixMicro(micros), 5*time.Second, "unix time in utc")
	assert.WithinDuration(t, time.UnixMicro(micros), c.clock.now(), 100*time.Millisecond, "now follows the database clock")

	// 假装数据库的时钟比本机快一小时：在外层的 FROM 前面加上一小时
	c.clock.query = strings.Replace(oracle.timeSQL(), " FROM (", " + 3600000000 FROM (", 1)
	c.clock.synced = time.Time{}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.WithinDuration(t, time.UnixMicro(micros).Add(time.Hour), c.clock.now(), time.Second)
}

// TestOracleConcurrent 多个连接同时写同一行：MERGE 同时插入同一个主键时，后一个报 ORA-00001 后重新执行，
// 不把错误返回；同时往一个分区发送时序号连续不重复。
func TestOracleConcurrent(t *testing.T) {
	c := newConn(t, oracleDB, nil, 0)
	const workers, rounds = 8, 20
	// 连接池默认只留 2 个空闲连接，每轮都要重新建连接；短时间建太多连接时 Oracle Free 的监听报 ORA-12516
	pool, err := c.db.DB()
	require.NoError(t, err)
	pool.SetMaxIdleConns(2 * workers)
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
}
