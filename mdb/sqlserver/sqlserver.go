// Package sqlserver 是 mdb 包的 SQL Server 驱动，在 init() 里以 sqlserver 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: sqlserver：
//
//	import _ "github.com/qq1060656096/drugox/mdb/sqlserver"
//
// Use 用 USE [库名] 切库；Connection.WithDatabase 设置 DSN 的 database 参数。
// 底层用 gorm.io/driver/sqlserver 打开连接池，用 github.com/microsoft/go-mssqldb 解析 DSN。
//
// 插入时 clause.OnConflict 按 Columns 里的列判断冲突，和其他数据库一样；gorm.io/driver/sqlserver 自己只按主键判断。
// 表上有 INSERT 触发器时也能插入并取回自增 ID，gorm.io/driver/sqlserver 自己会失败。
package sqlserver

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/microsoft/go-mssqldb/msdsn"
	gormsqlserver "gorm.io/driver/sqlserver"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Name 是本驱动注册的名字。
const Name = "sqlserver"

// maxIdentLen 是 SQL Server 标识符（sysname）的最大字符数。
const maxIdentLen = 128

func init() {
	mdb.Register(Name, Driver{})
}

// Driver 是 SQL Server 驱动，实现 mdb.Driver。
type Driver struct{}

var _ mdb.Driver = Driver{}

// Dialector 用 gorm.io/driver/sqlserver 创建 Dialector，插入时按 clause.OnConflict 的 Columns 判断冲突，见包文档。
func (Driver) Dialector(_ context.Context, dsn string) gorm.Dialector {
	return dialector{&gormsqlserver.Dialector{Config: &gormsqlserver.Config{DSN: dsn}}}
}

// DSNWithDatabase 把 dsn 的库名换成 database，其他参数保持不变。
// dsn 可以是 URL（sqlserver://...）、ADO（server=...;user id=...）或 ODBC（odbc:server=...）格式。
// 结果里解析出的库名不是 database 时（如原 DSN 末尾有没闭合的引号）返回错误。
func (Driver) DSNWithDatabase(dsn, database string) (string, error) {
	if err := checkName(database); err != nil {
		return "", err
	}
	if _, err := msdsn.Parse(dsn); err != nil {
		return "", fmt.Errorf("sqlserver: parse dsn: %w", err)
	}

	var out string
	switch {
	case strings.HasPrefix(dsn, "sqlserver://"):
		u, _ := url.Parse(dsn) // msdsn.Parse 对 sqlserver:// 开头的 DSN 也是用 url.Parse 解析的，上面成功了这里就不会出错
		// 参数名不区分大小写，同一个参数出现两次会报错，所以先删掉所有写法的 database
		q := u.Query()
		for k := range q {
			if strings.EqualFold(k, "database") {
				q.Del(k)
			}
		}
		q.Set("database", database)
		u.RawQuery = q.Encode()
		out = u.String()
	case strings.HasPrefix(dsn, "odbc:"):
		// ODBC 格式里后出现的同名参数覆盖前面的；花括号里的 } 写成两个
		out = strings.TrimRight(dsn, "; ") + ";database={" + strings.ReplaceAll(database, "}", "}}") + "}"
	default:
		// ADO 格式里后出现的同名参数覆盖前面的（initial catalog 是 database 的别名）；双引号里的 " 写成两个
		out = strings.TrimRight(dsn, "; ") + `;database="` + strings.ReplaceAll(database, `"`, `""`) + `"`
	}

	cfg, err := msdsn.Parse(out)
	if err != nil {
		return "", fmt.Errorf("sqlserver: dsn with database %q: %w", database, err)
	}
	// 原 DSN 末尾有没闭合的引号时，加上的 database 会被吞进前一个参数的值里：
	// 解析不报错，但连的还是原来的库或默认库，所以要核对解析出的库名
	if cfg.Database != database {
		return "", fmt.Errorf("sqlserver: dsn with database %q: database is not applied, check the quotes in the dsn", database)
	}
	return out, nil
}

// UseStatement 返回 USE [database]，库名里的 ] 写成两个。
func (Driver) UseStatement(database string) (string, error) {
	if err := checkName(database); err != nil {
		return "", err
	}
	return "USE [" + strings.ReplaceAll(database, "]", "]]") + "]", nil
}

// checkName 检查库名：不能为空，不能含 NUL，不能超过 128 个字符。
func checkName(name string) error {
	switch {
	case name == "":
		return errors.New("sqlserver: empty database name")
	case strings.ContainsRune(name, 0):
		return errors.New("sqlserver: database name contains NUL")
	case len([]rune(name)) > maxIdentLen:
		return fmt.Errorf("sqlserver: database name longer than %d characters", maxIdentLen)
	}
	return nil
}
