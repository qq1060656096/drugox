//go:build integration

package database

import (
	"bytes"
	"database/sql"
	"strings"
	"testing"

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
	assert.EqualError(t, settingsError(t, oracleDB, s), "database queue.default: oracle commit_wait is nowait, "+
		"the queue needs commits to wait for the redo log so that a sent message survives a crash: "+
		"set COMMIT_WAIT to WAIT on the server and in the session")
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
	err = db.DB().Raw("SELECT COUNT(*) FROM v$parameter").Scan(&n).Error
	require.ErrorContains(t, err, "ORA-00942", "the app user cannot read v$parameter")

	c := connOn(t, env, map[string]int{"orders": 1}, 0)
	recs := []mqueue.Record{{Topic: "orders", Key: "k", Value: []byte("v")}}
	require.NoError(t, c.Send(t.Context(), "default", recs), "commit_wait is not checked without the privilege")
	out, err := c.Read(t.Context(), "orders", 0, 0, 10)
	require.NoError(t, err)
	require.Len(t, out, 1)
	assert.Equal(t, "v", string(out[0].Value))
}

// TestOracleLargeValues 超过 32 KiB 的 key、内容能写进 BLOB，一条 INSERT ALL 里写几条也可以；
// 长度为 0 的内容 Oracle 存成 NULL，读出来是没有内容。
func TestOracleLargeValues(t *testing.T) {
	c := newConn(t, oracleDB, map[string]int{"orders": 1}, 0)
	key := strings.Repeat("k", 40<<10)
	big := bytes.Repeat([]byte("0123456789"), 30<<10) // 300 KiB
	in := []mqueue.Record{
		{Topic: "orders", Key: key, Value: big},
		{Topic: "orders", Key: key, Value: big[:100<<10]},
		{Topic: "orders", Key: key, Value: []byte{}},
		{Topic: "orders", Key: key, Value: make([]byte, 2<<20)}, // 一条超过 insertBytes，单独一条语句
	}
	require.NoError(t, c.Send(t.Context(), "default", in))
	out, err := c.Read(t.Context(), "orders", 0, 0, 10)
	require.NoError(t, err)
	require.Len(t, out, len(in))
	assert.Equal(t, key, out[0].Key)
	assert.Equal(t, big, out[0].Value)
	assert.Equal(t, big[:100<<10], out[1].Value)
	assert.Empty(t, out[2].Value)
	assert.Len(t, out[3].Value, 2<<20)
}

func TestOracleClock(t *testing.T) {
	testClock(t, newConn(t, oracleDB, map[string]int{"orders": 1}, 0), oracle)
}
