package mmigrate

import (
	"path/filepath"
	"testing"

	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 mdb 的 sqlite 驱动
)

// TestSQLite 在 SQLite 上跑共用的迁移套件。SQLite 是本地文件，不需要外部服务，放在单元测试里；
// 它不能切库，跳过多库用例。
func TestSQLite(t *testing.T) {
	runSuite(t, sqliteBackend)
}

// sqliteBackend 是 SQLite 的 backend：每个库是临时目录里的一个文件。
var sqliteBackend = backend{
	driver: "sqlite",
	newDSN: func(t *testing.T) string { return filepath.Join(t.TempDir(), "app.db") },
}
