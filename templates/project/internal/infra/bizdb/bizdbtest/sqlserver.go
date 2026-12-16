//go:build drugox_sqlserver

package bizdbtest

import (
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
const envDSN = "BIZDB_TEST_SQLSERVER_DSN"

// seq 让同一个进程里建的库名不重复。
var seq atomic.Int64

// connConfig 新建一个临时库，返回连到它的连接 name 的配置，测试结束时删库。没设置 envDSN 时跳过测试。
func connConfig(t testing.TB, name string) mdb.ConnConfig {
	t.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		t.Skipf("set %s to run tests against SQL Server", envDSN)
	}
	db := fmt.Sprintf("bizdbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: sqlserver.Name, DSN: dsn}}})
	require.NoError(t, err)
	defer admin.Close()
	require.NoError(t, admin.MustConn("admin", "default").Exec("CREATE DATABASE ["+db+"]").Error)
	t.Cleanup(func() {
		admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: sqlserver.Name, DSN: dsn}}})
		if err == nil {
			// 先断开还连着这个库的会话，否则删不掉
			admin.MustConn("admin", "default").Exec("IF DB_ID(N'" + db + "') IS NOT NULL BEGIN " +
				"ALTER DATABASE [" + db + "] SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE [" + db + "]; END")
			_ = admin.Close()
		}
	})
	target, err := sqlserver.Driver{}.DSNWithDatabase(dsn, db)
	require.NoError(t, err)
	return mdb.ConnConfig{Driver: sqlserver.Name, DSN: target, MaxOpenConns: 10}
}
