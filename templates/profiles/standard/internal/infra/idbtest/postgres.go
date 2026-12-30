//go:build drugox_postgres

package idbtest

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

// envDSN 是 PostgreSQL 项目测试用的 DSN 的环境变量：连到一个库，要有在库里建 schema、删 schema 的权限。
const envDSN = "IDB_TEST_POSTGRES_DSN"

// seq 让同一个进程里建的 schema 名不重复。
var seq atomic.Int64

// Conn 在 envDSN 的库里新建一个临时 schema，返回连到它的连接 name 的配置，测试结束时删掉 schema。
// 没设置 envDSN 时跳过测试。
//
// search_path 是这个 schema 加 public。表都建在临时 schema 里；加 public 是为了用扩展：一个库里同一个扩展只能装一份，
// 所以迁移要写 CREATE EXTENSION IF NOT EXISTS ... WITH SCHEMA public，不写时它装进第一个临时 schema，别的测试看不到，
// 还会跟着 schema 一起删掉。临时 schema 里没有的表也会到 public 里找，所以 envDSN 要连 public 里没有业务表的库，
// 不要连开发库：忘了建表的测试会读写到开发库的同名表，而不是报错。
func Conn(tb testing.TB, name string) mdb.ConnConfig {
	tb.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		tb.Skipf("set %s to run tests against PostgreSQL", envDSN)
	}
	schema := fmt.Sprintf("idbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(tb.Context(), mdb.Config{"admin": {"default": {Driver: postgres.Name, DSN: dsn}}})
	require.NoError(tb, err)
	defer func() { _ = admin.Close() }()
	require.NoError(tb, admin.MustConn("admin", "default").DB().Exec("CREATE SCHEMA "+schema).Error)
	tb.Cleanup(func() {
		admin, err := mdb.New(context.Background(), mdb.Config{"admin": {"default": {Driver: postgres.Name, DSN: dsn}}})
		if err == nil {
			admin.MustConn("admin", "default").DB().Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
			_ = admin.Close()
		}
	})
	target, err := postgres.Driver{}.DSNWithDatabase(dsn, schema)
	require.NoError(tb, err)
	// DSNWithDatabase 只能写一个 schema，在带引号的 schema 名后面补上 public；URL 里引号转义成 %22
	target = strings.NewReplacer(schema+`%22`, schema+`%22,public`, schema+`"`, schema+`",public`).Replace(target)
	return mdb.ConnConfig{Driver: postgres.Name, DSN: target, MaxOpenConns: 10}
}
