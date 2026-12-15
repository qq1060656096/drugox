//go:build drugox_mysql

package bizdbtest

import (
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
const envDSN = "BIZDB_TEST_MYSQL_DSN"

// seq 让同一个进程里建的库名不重复。
var seq atomic.Int64

// connConfig 新建一个临时库，返回连到它的连接 name 的配置，测试结束时删库。没设置 envDSN 时跳过测试。
func connConfig(t testing.TB, name string) mdb.ConnConfig {
	t.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		t.Skipf("set %s to run tests against MySQL", envDSN)
	}
	db := fmt.Sprintf("bizdbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: mysql.Name, DSN: dsn}}})
	require.NoError(t, err)
	defer admin.Close()
	require.NoError(t, admin.MustConn("admin", "default").Exec("CREATE DATABASE `"+db+"`").Error)
	t.Cleanup(func() {
		admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: mysql.Name, DSN: dsn}}})
		if err == nil {
			admin.MustConn("admin", "default").Exec("DROP DATABASE IF EXISTS `" + db + "`")
			_ = admin.Close()
		}
	})
	target, err := mysql.Driver{}.DSNWithDatabase(dsn, db)
	require.NoError(t, err)
	return mdb.ConnConfig{Driver: mysql.Name, DSN: target, MaxOpenConns: 10}
}
