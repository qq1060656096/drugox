// Package sqlite 是 mdb 包的 SQLite 驱动，在 init() 里以 sqlite 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: sqlite：
//
//	import _ "github.com/qq1060656096/drugox/mdb/sqlite"
//
// SQLite 一个文件就是一个库。Use 和 WithDatabase 都返回 mdb.ErrUseNotSupported。
// 要打开另一个文件，应使用新的 DSN 调用 Manager.AddConn。
//
// 底层用 gorm.io/driver/sqlite（github.com/mattn/go-sqlite3），需要 cgo：CGO_ENABLED=0 编译时可以通过，
// 但打开连接会失败。
package sqlite

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	gormsqlite "gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Name 是本驱动注册的名字。
const Name = "sqlite"

func init() {
	mdb.Register(Name, Driver{})
}

// Driver 是 SQLite 驱动，实现 mdb.Driver。
type Driver struct{}

var _ mdb.Driver = Driver{}

// Dialector 用 gorm.io/driver/sqlite 创建 Dialector，dsn 是数据库文件路径，可以带 go-sqlite3 的参数。
//
// SQLite 打开时会建数据库文件，但不会建它所在的目录。目录不存在时打开前就报错，错误里带目录和文件路径，
// 如 sqlite: directory "runtime" of database file "runtime/app.db" does not exist；
// go-sqlite3 自己只报 unable to open database file。只带路径，不带 DSN 里的参数。
func (Driver) Dialector(_ context.Context, dsn string) gorm.Dialector {
	return dialector{gormsqlite.Open(dsn).(*gormsqlite.Dialector)}
}

// dialector 在 gorm.io/driver/sqlite 的 Dialector 打开连接前检查数据库文件所在的目录。
type dialector struct {
	*gormsqlite.Dialector
}

// Initialize 检查数据库文件所在的目录存在，再交给 gorm.io/driver/sqlite 打开连接。
func (d dialector) Initialize(db *gorm.DB) error {
	if file := databaseFile(d.DSN); file != "" {
		dir := filepath.Dir(file)
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("sqlite: directory %q of database file %q does not exist", dir, file)
		}
	}
	return d.Dialector.Initialize(db)
}

// databaseFile 返回 dsn 里的数据库文件路径：去掉 file: 前缀和 ? 后面的参数。内存库返回空串。
func databaseFile(dsn string) string {
	path, query, _ := strings.Cut(strings.TrimPrefix(dsn, "file:"), "?")
	if path == "" || strings.HasPrefix(path, ":memory:") || strings.Contains(query, "mode=memory") {
		return ""
	}
	return path
}

// DSNWithDatabase 总是返回 mdb.ErrUseNotSupported：SQLite 不能切库。
func (Driver) DSNWithDatabase(string, string) (string, error) {
	return "", mdb.ErrUseNotSupported
}

// UseStatement 总是返回 mdb.ErrUseNotSupported：SQLite 不能切库。
func (Driver) UseStatement(string) (string, error) {
	return "", mdb.ErrUseNotSupported
}
