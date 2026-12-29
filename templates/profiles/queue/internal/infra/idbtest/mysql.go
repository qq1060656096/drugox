//go:build drugox_mysql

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
	"github.com/qq1060656096/drugox/mdb/mysql"
)

// envDSN 是 MySQL 项目测试用的 DSN 的环境变量：不带库名，要有建库、删库的权限。
const envDSN = "IDB_TEST_MYSQL_DSN"

// seq 让同一个进程里建的库名不重复。
var seq atomic.Int64

// Conn 新建一个临时库，返回连到它的连接 name 的配置，测试结束时删库。没设置 envDSN 时跳过测试。
func Conn(tb testing.TB, name string) mdb.ConnConfig {
	tb.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		tb.Skipf("set %s to run tests against MySQL", envDSN)
	}
	db := fmt.Sprintf("idbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(tb.Context(), mdb.Config{"admin": {"default": {Driver: mysql.Name, DSN: dsn}}})
	require.NoError(tb, err)
	defer func() { _ = admin.Close() }()
	require.NoError(tb, admin.MustConn("admin", "default").DB().Exec("CREATE DATABASE `"+db+"`").Error)
	tb.Cleanup(func() {
		admin, err := mdb.New(context.Background(), mdb.Config{"admin": {"default": {Driver: mysql.Name, DSN: dsn}}})
		if err == nil {
			admin.MustConn("admin", "default").DB().Exec("DROP DATABASE IF EXISTS `" + db + "`")
			_ = admin.Close()
		}
	})
	target, err := mysql.Driver{}.DSNWithDatabase(dsn, db)
	require.NoError(tb, err)
	return mdb.ConnConfig{Driver: mysql.Name, DSN: target, MaxOpenConns: 10}
}
