// Package sqlite 是 mdb 包的 SQLite 驱动，在 init() 里以 sqlite 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: sqlite：
//
//	import _ "github.com/qq1060656096/drugox/mdb/sqlite"
//
// SQLite 一个文件就是一个库，不能在连接上切换，所以 sqlite 连接不能配 db_names，也不能 AddDatabase，
// 只能用 Conn 当单库使用。
//
// 底层用 gorm.io/driver/sqlite（github.com/mattn/go-sqlite3），需要 cgo：CGO_ENABLED=0 编译时可以通过，
// 但打开连接会失败。
package sqlite

import (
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
func (Driver) Dialector(dsn string) gorm.Dialector {
	return gormsqlite.Open(dsn)
}

// DSNWithDatabase 总是返回 mdb.ErrUseNotSupported：SQLite 不能切库。
func (Driver) DSNWithDatabase(string, string) (string, error) {
	return "", mdb.ErrUseNotSupported
}

// UseStatement 总是返回 mdb.ErrUseNotSupported：SQLite 不能切库。
func (Driver) UseStatement(string) (string, error) {
	return "", mdb.ErrUseNotSupported
}
