// Package oracle 是 mdb 包的 Oracle 驱动，在 init() 里以 oracle 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: oracle：
//
//	import _ "github.com/qq1060656096/drugox/mdb/oracle"
//
// Oracle 不能在一个连接上换库，所以 mdb 的"库"在这里是 schema。
// Use 执行 ALTER SESSION SET CURRENT_SCHEMA，schema 不存在时切库失败；Connection.WithDatabase 在 DSN 上加
// alterSession 参数，连上时设置 CURRENT_SCHEMA。schema 名按 Oracle 不加引号时的规则转成大写，
// 例如传入 tenant_1 对应 schema TENANT_1。
//
// 表名、列名不加引号（gorm-oracle 的 SkipQuoteIdentifiers），Oracle 按大写匹配，和其他数据库一样不区分大小写：
// 建表时名字不加引号，gorm 的模型、Where("status = ?") 这样手写的条件和 SQL 在各种数据库上写法相同。
// 名字不能是 Oracle 的保留字（如 level、size、comment、date、user），否则要改名。
//
// 底层用 github.com/oracle-samples/gorm-oracle（gorm 文档推荐的 Oracle 驱动，基于 godror）打开连接池，
// 用 godror 解析 DSN。godror 需要 cgo，运行的机器上要装 Oracle Instant Client。
//
// clause.OnConflict 写了 DoNothing 的插入，几个事务同时插入同一个值时也不返回错误，和其他数据库一样；gorm-oracle 自己会返回 ORA-00001。
package oracle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/godror/godror/dsn"
	gormoracle "github.com/oracle-samples/gorm-oracle/oracle"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Name 是本驱动注册的名字。
const Name = "oracle"

// maxIdentLen 是 Oracle 标识符的最大字节数（12.2 及以上）。
const maxIdentLen = 128

func init() {
	mdb.Register(Name, Driver{})
}

// Driver 是 Oracle 驱动，实现 mdb.Driver。
type Driver struct{}

var _ mdb.Driver = Driver{}

// Dialector 用 gorm-oracle 创建 Dialector，dsn 是 godror 的格式，
// 如 user="scott" password="tiger" connectString="dbhost:1521/orclpdb1"。表名、列名不加引号，见包文档。
func (Driver) Dialector(_ context.Context, dsn string) gorm.Dialector {
	return dialector{&gormoracle.Dialector{Config: &gormoracle.Config{DataSourceName: dsn, SkipQuoteIdentifiers: true}}}
}

// DSNWithDatabase 在 dsn 上加 alterSession="CURRENT_SCHEMA=..."，连上时把当前 schema 设成 database，
// 其他参数保持不变；dsn 里原有的 CURRENT_SCHEMA 设置被替换。
func (Driver) DSNWithDatabase(s, database string) (string, error) {
	if err := checkSchema(database); err != nil {
		return "", err
	}
	p, err := dsn.Parse(s)
	if err != nil {
		return "", fmt.Errorf("oracle: parse dsn: %w", err)
	}
	p.AlterSession = slices.DeleteFunc(p.AlterSession, func(kv [2]string) bool {
		return strings.EqualFold(kv[0], "CURRENT_SCHEMA")
	})
	p.AlterSession = append(p.AlterSession, [2]string{"CURRENT_SCHEMA", quoteSchema(database)})
	return p.StringWithPassword(), nil
}

// UseStatement 返回 ALTER SESSION SET CURRENT_SCHEMA = "<大写的 database>"。
func (Driver) UseStatement(database string) (string, error) {
	if err := checkSchema(database); err != nil {
		return "", err
	}
	return "ALTER SESSION SET CURRENT_SCHEMA = " + quoteSchema(database), nil
}

// checkSchema 检查 schema 名：不能为空，不能超过 128 字节，不能含双引号和 NUL（Oracle 的引号标识符里不允许）。
func checkSchema(name string) error {
	switch {
	case name == "":
		return errors.New("oracle: empty schema name")
	case len(name) > maxIdentLen:
		return fmt.Errorf("oracle: schema name longer than %d bytes", maxIdentLen)
	case strings.ContainsAny(name, "\"\x00"):
		return errors.New(`oracle: schema name contains " or NUL`)
	}
	return nil
}

// quoteSchema 把 schema 名转成大写并加双引号，同 Oracle 对不加引号的标识符的处理。
func quoteSchema(name string) string {
	return `"` + strings.ToUpper(name) + `"`
}
