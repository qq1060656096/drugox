//go:build !drugox_mysql && !drugox_postgres && !drugox_sqlserver && !drugox_oracle

package bizdbtest

import (
	"path/filepath"
	"testing"

	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 SQLite 驱动
)

// connConfig 返回连接 name 的配置：测试临时目录里的一个 SQLite 文件。
func connConfig(t testing.TB, name string) mdb.ConnConfig {
	return mdb.ConnConfig{
		Driver:       "sqlite",
		DSN:          filepath.Join(t.TempDir(), name+".db") + "?_journal_mode=WAL&_busy_timeout=5000",
		MaxOpenConns: 1,
	}
}
