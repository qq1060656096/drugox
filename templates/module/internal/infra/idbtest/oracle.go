//go:build drugox_oracle

package idbtest

import (
	"context"
	"fmt"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	godsn "github.com/godror/godror/dsn"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/oracle"
)

// envDSN 是 Oracle 项目测试用的 DSN 的环境变量：要有建用户、删用户，在别的 schema 里建表、读写的权限，如 system。
const envDSN = "IDB_TEST_ORACLE_DSN"

// seq 让同一个进程里建的 schema 名不重复。
var seq atomic.Int64

// withRetry 让连接串里是 Easy Connect（主机:端口/服务名）且没带参数的 s 在连接被拒绝时隔一秒再试。
// 各个包的测试并行跑，每秒新建几十个连接时，监听器来不及更新负载，会拒绝新连接（ORA-12516）。
// 别的写法（带参数、连接描述符、tnsnames.ora 里的别名）原样返回，要重试的话写在里面。
func withRetry(s string) (string, error) {
	p, err := godsn.Parse(s)
	if err != nil {
		return "", fmt.Errorf("parse %s: %w", envDSN, err)
	}
	if !strings.Contains(p.ConnectString, "/") || strings.ContainsAny(p.ConnectString, "?(") {
		return s, nil
	}
	p.ConnectString += "?retry_count=5&retry_delay=1"
	return p.StringWithPassword(), nil
}

// Conn 新建一个临时 schema（不能登录的用户），返回连到它的连接 name 的配置（当前 schema 是它），
// 测试结束时删掉。没设置 envDSN 时跳过测试。
func Conn(tb testing.TB, name string) mdb.ConnConfig {
	tb.Helper()
	dsn := os.Getenv(envDSN)
	if dsn == "" {
		tb.Skipf("set %s to run tests against Oracle", envDSN)
	}
	dsn, err := withRetry(dsn)
	require.NoError(tb, err)
	schema := fmt.Sprintf("idbtest_%d_%d_%s", os.Getpid(), seq.Add(1)+time.Now().UnixNano()%1000000, name)
	admin, err := mdb.New(tb.Context(), mdb.Config{"admin": {"default": {Driver: oracle.Name, DSN: dsn}}})
	require.NoError(tb, err)
	defer func() { _ = admin.Close() }()
	require.NoError(tb, admin.MustConn("admin", "default").DB().Exec("CREATE USER "+schema+" NO AUTHENTICATION QUOTA UNLIMITED ON USERS").Error)
	tb.Cleanup(func() {
		admin, err := mdb.New(context.Background(), mdb.Config{"admin": {"default": {Driver: oracle.Name, DSN: dsn}}})
		if err == nil {
			admin.MustConn("admin", "default").DB().Exec("DROP USER " + schema + " CASCADE")
			_ = admin.Close()
		}
	})
	target, err := oracle.Driver{}.DSNWithDatabase(dsn, schema)
	require.NoError(tb, err)
	return mdb.ConnConfig{Driver: oracle.Name, DSN: target, MaxOpenConns: 10}
}
