//go:build drugox_sqlserver

package idbtest

import (
	"context"
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlserver"
)

// envDSN 是 SQL Server 项目测试用的 DSN 的环境变量：不带库名，要有建库、删库的权限。
const envDSN = "IDB_TEST_SQLSERVER_DSN"

// seq 让同一个进程里建的库名不重复。
var seq atomic.Int64

// Conn 新建一个临时库，返回连到它的连接 name 的配置，测试结束时删库。没设置 envDSN 时跳过测试。
func Conn(tb testing.TB, name string) mdb.ConnConfig {
	tb.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		tb.Skipf("set %s to run tests against SQL Server", envDSN)
	}
	db := fmt.Sprintf("idbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(tb.Context(), mdb.Config{"admin": {"default": {Driver: sqlserver.Name, DSN: dsn}}})
	require.NoError(tb, err)
	defer func() { _ = admin.Close() }()
	// 排序规则和 docker/sqlserver 里建的库一样
	require.NoError(tb, admin.MustConn("admin", "default").DB().Exec("CREATE DATABASE ["+db+"] COLLATE Latin1_General_100_CI_AS_SC").Error)
	tb.Cleanup(func() {
		admin, err := mdb.New(context.Background(), mdb.Config{"admin": {"default": {Driver: sqlserver.Name, DSN: dsn}}})
		if err == nil {
			// 先断开还连着这个库的会话，否则删不掉
			admin.MustConn("admin", "default").DB().Exec("IF DB_ID(N'" + db + "') IS NOT NULL BEGIN " +
				"ALTER DATABASE [" + db + "] SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE [" + db + "]; END")
			_ = admin.Close()
		}
	})
	target, err := sqlserver.Driver{}.DSNWithDatabase(dsn, db)
	require.NoError(tb, err)
	return mdb.ConnConfig{Driver: sqlserver.Name, DSN: target, MaxOpenConns: 10}
}
