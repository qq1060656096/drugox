// Package mysql 是 mdb 包的 MySQL 驱动，在 init() 里以 mysql 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: mysql：
//
//	import _ "github.com/qq1060656096/drugox/mdb/mysql"
//
// 底层用 gorm.io/driver/mysql 打开连接池，用 github.com/go-sql-driver/mysql 解析和生成 DSN。
package mysql

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net"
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

// Dialector 用 gorm.io/driver/mysql 创建 Dialector，初始化时的连接随 ctx 停止。
// DSN 写错时打开连接返回的错误里不带密码，见 parseDSN。
func (Driver) Dialector(ctx context.Context, dsn string) gorm.Dialector {
	return dialector{gormmysql.Open(dsn).(*gormmysql.Dialector), ctx}
}

// dialector 让 gorm.io/driver/mysql 的 Dialector 在打开连接前检查 DSN，初始化时响应 ctx。
type dialector struct {
	*gormmysql.Dialector
	ctx context.Context
}

// Initialize 检查 DSN 能解析，按 ctx 建好一条连接，再交给 gorm.io/driver/mysql 初始化。
// 它查询服务器版本时不带期限，要是由这条查询来建连接，服务器不应答握手时会一直等下去。
func (d dialector) Initialize(db *gorm.DB) error {
	if _, err := parseDSN(d.DSN); err != nil {
		return err
	}
	pool, err := sql.Open(gormmysql.DefaultDriverName, d.DSN)
	if err != nil {
		return err
	}
	db.ConnPool, d.Conn = pool, pool // 出错时 gorm.Open 关闭 db.ConnPool
	if err := pool.PingContext(d.ctx); err != nil {
		var network net.UnknownNetworkError // 写了地址的网络名，连接时才发现不认识
		if errors.As(err, &network) {
			return errUnknownNetwork
		}
		return err
	}
	return d.Dialector.Initialize(db)
}

// errUnknownNetwork 表示 DSN 里 @ 后面不是认识的网络名，多半是漏写了 tcp。
var errUnknownNetwork = errors.New("mysql: unknown network in dsn, write it as user:password@tcp(host:port)/dbname")

// parseDSN 解析 dsn。漏写 tcp 时 go-sql-driver 把 @ 后面的内容当成网络名放进错误，密码里有 @ 时那是密码的后半段，
// 所以换成 errUnknownNetwork。
func parseDSN(dsn string) (*gosqlmysql.Config, error) {
	cfg, err := gosqlmysql.ParseDSN(dsn)
	switch {
	case err == nil:
		return cfg, nil
	case strings.HasPrefix(err.Error(), "default addr for network"):
		return nil, errUnknownNetwork
	}
	return nil, fmt.Errorf("mysql: parse dsn: %w", err)
}

// DSNWithDatabase 解析 dsn，把库名换成 database 后重新生成 DSN，其他参数保持不变。
func (Driver) DSNWithDatabase(dsn, database string) (string, error) {
	if err := checkName(database); err != nil {
		return "", err
	}
	cfg, err := parseDSN(dsn)
	if err != nil {
		return "", err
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
