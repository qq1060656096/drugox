//go:build drugox_postgres

package bizdbtest

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

// envDSN 是 PostgreSQL 项目测试用的 DSN 的环境变量：连到一个库，要有在库里建 schema、删 schema 的权限。
const envDSN = "BIZDB_TEST_POSTGRES_DSN"

// seq 让同一个进程里建的 schema 名不重复。
var seq atomic.Int64

// connConfig 在 envDSN 的库里新建一个临时 schema，返回连到它的连接 name 的配置（search_path 是这个 schema），
// 测试结束时删掉 schema。没设置 envDSN 时跳过测试。
func connConfig(t testing.TB, name string) mdb.ConnConfig {
	t.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		t.Skipf("set %s to run tests against PostgreSQL", envDSN)
	}
	schema := fmt.Sprintf("bizdbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: postgres.Name, DSN: dsn}}})
	require.NoError(t, err)
	defer admin.Close()
	require.NoError(t, admin.MustConn("admin", "default").Exec("CREATE SCHEMA "+schema).Error)
	t.Cleanup(func() {
		admin, err := mdb.New(mdb.Config{"admin": {"default": {Driver: postgres.Name, DSN: dsn}}})
		if err == nil {
			admin.MustConn("admin", "default").Exec("DROP SCHEMA IF EXISTS " + schema + " CASCADE")
			_ = admin.Close()
		}
	})
	target, err := postgres.Driver{}.DSNWithDatabase(dsn, schema)
	require.NoError(t, err)
	return mdb.ConnConfig{Driver: postgres.Name, DSN: target, MaxOpenConns: 10}
}
