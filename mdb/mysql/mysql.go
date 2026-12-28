// Package mysql 是 mdb 包的 MySQL 驱动，在 init() 里以 mysql 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: mysql：
//
//	import _ "github.com/qq1060656096/drugox/mdb/mysql"
//
// 底层用 gorm.io/driver/mysql 打开连接池，用 github.com/go-sql-driver/mysql 解析和生成 DSN。
package mysql

import (
	"errors"
	"fmt"
	"strings"

	gosqlmysql "github.com/go-sql-driver/mysql"
	gormmysql "gorm.io/driver/mysql"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Name 是本驱动注册的名字。
const Name = "mysql"

func init() {
	mdb.Register(Name, Driver{})
}

// Driver 是 MySQL 驱动，实现 mdb.Driver。
type Driver struct{}

var _ mdb.Driver = Driver{}

// Dialector 用 gorm.io/driver/mysql 创建 Dialector。
func (Driver) Dialector(dsn string) gorm.Dialector {
	return gormmysql.Open(dsn)
}

// DSNWithDatabase 解析 dsn，把库名换成 database 后重新生成 DSN，其他参数保持不变。
func (Driver) DSNWithDatabase(dsn, database string) (string, error) {
	if err := checkName(database); err != nil {
		return "", err
	}
	cfg, err := gosqlmysql.ParseDSN(dsn)
	if err != nil {
		return "", fmt.Errorf("mysql: parse dsn: %w", err)
	}
	cfg.DBName = database
	return cfg.FormatDSN(), nil
}

// UseStatement 返回 USE `database`，库名里的反引号写成两个。
func (Driver) UseStatement(database string) (string, error) {
	if err := checkName(database); err != nil {
		return "", err
	}
	return "USE " + quoteIdent(database), nil
}

// quoteIdent 用反引号包裹标识符，内部的反引号写成两个（MySQL 的转义规则）。
func quoteIdent(name string) string {
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}

// checkName 对切库和派生连接串使用相同的标识符检查。
func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("mysql: empty database name")
	case strings.ContainsRune(name, 0):
		return errors.New("mysql: database name contains NUL")
	case len([]rune(name)) > 64:
		return errors.New("mysql: database name longer than 64 characters")
	}
	return nil
}
