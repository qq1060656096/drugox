// Package postgres 是 mdb 包的 PostgreSQL 驱动，在 init() 里以 postgres 为名注册。
//
// 应用空导入本包后，配置里就可以写 driver: postgres：
//
//	import _ "github.com/qq1060656096/drugox/mdb/postgres"
//
// PostgreSQL 不能在一个连接上换库，所以 mdb 的"库"在这里是 schema。
// Use 把连接的 search_path 设成这个 schema，schema 不存在时切库失败；Connection.WithDatabase 在 DSN 上加 search_path 参数。
// schema 名原样使用（加引号，区分大小写），PostgreSQL 里不加引号建的 schema 名是小写。
//
// 底层用 gorm.io/driver/postgres（pgx）打开连接池。
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	gormpostgres "gorm.io/driver/postgres"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// Name 是本驱动注册的名字。
const Name = "postgres"

// maxIdentLen 是 PostgreSQL 标识符的最大字节数（NAMEDATALEN-1），更长的名字会被 PostgreSQL 截断。
const maxIdentLen = 63

func init() {
	mdb.Register(Name, Driver{})
}

// Driver 是 PostgreSQL 驱动，实现 mdb.Driver。
type Driver struct{}

var _ mdb.Driver = Driver{}

// Dialector 用 gorm.io/driver/postgres 创建 Dialector，并打开 GORM 的 QueryFields，见 dialector。
func (Driver) Dialector(_ context.Context, dsn string) gorm.Dialector {
	return dialector{gormpostgres.Open(dsn).(*gormpostgres.Dialector)}
}

// dialector 让查询写明列名，不用 SELECT *。
//
// pgx 在每条连接上缓存预编译的语句。表加了列以后，SELECT * 的结果列跟着变，
// 缓存的语句会报 cached plan must not change result type：先执行迁移、后换实例时，还在运行的旧实例就会失败。
type dialector struct {
	*gormpostgres.Dialector
}

// Apply 在 gorm.Open 时打开 QueryFields，其余的照 gorm 的驱动设置，如标识符最长 63 个字符。
func (d dialector) Apply(cfg *gorm.Config) error {
	cfg.QueryFields = true
	return d.Dialector.Apply(cfg)
}

// DSNWithDatabase 在 dsn 上加 search_path 参数，连上之后 search_path 就是 schema database，其他参数保持不变。
// dsn 可以是 URL（postgres://...）或 keyword/value（host=... dbname=...）格式。
// dsn 解析不了，或者结果里解析出的 search_path 不是 schema database 时（如 dsn 以空值 password= 结尾）返回错误。
func (Driver) DSNWithDatabase(dsn, database string) (string, error) {
	if err := checkSchema(database); err != nil {
		return "", err
	}
	// 和连接时一样用 pgconn 解析，没闭合的引号、结尾的反斜杠在这里就报错
	if _, err := pgconn.ParseConfig(dsn); err != nil {
		return "", fmt.Errorf("postgres: parse dsn: %w", err)
	}

	value := quoteIdent(database)
	var out string
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, _ := url.Parse(dsn) // pgconn.ParseConfig 也是用 url.Parse 解析 URL 的，上面成功了这里就不会出错
		q := u.Query()
		q.Set("search_path", value)
		u.RawQuery = q.Encode()
		out = u.String()
	} else {
		// keyword/value 格式里同名参数后出现的覆盖前面的。不去掉 dsn 结尾的空格：
		// 它可能是转义的（password=abc\ ），去掉后反斜杠会转义掉下面加的分隔空格
		escaped := strings.ReplaceAll(strings.ReplaceAll(value, `\`, `\\`), `'`, `\'`)
		out = dsn + " search_path='" + escaped + "'"
	}

	// dsn 以没有引号的空值结尾时（如 password=），pgconn 会跳过等号后的空格，
	// 把加上的 search_path='...' 当成这个参数的值：解析不报错，但 search_path 没变，所以要核对
	cfg, err := pgconn.ParseConfig(out)
	if err != nil {
		return "", fmt.Errorf("postgres: dsn with schema %q: %w", database, err)
	}
	if cfg.RuntimeParams["search_path"] != value {
		return "", fmt.Errorf("postgres: dsn with schema %q: search_path is not applied, check the end of the dsn", database)
	}
	return out, nil
}

// UseStatement 返回把 search_path 设成 schema database 的语句。
// 用 regnamespace 转换检查 schema：不存在时语句报错，不会留下一个指向空 schema 的 search_path。
func (Driver) UseStatement(database string) (string, error) {
	if err := checkSchema(database); err != nil {
		return "", err
	}
	return "SELECT set_config('search_path', " + quoteLiteral(quoteIdent(database)) + "::regnamespace::text, false)", nil
}

// checkSchema 检查 schema 名：不能为空，不能超过 63 字节，不能含 NUL。
func checkSchema(name string) error {
	switch {
	case name == "":
		return errors.New("postgres: empty schema name")
	case len(name) > maxIdentLen:
		return fmt.Errorf("postgres: schema name longer than %d bytes", maxIdentLen)
	case strings.ContainsRune(name, 0):
		return errors.New("postgres: schema name contains NUL")
	}
	return nil
}

// quoteIdent 用双引号包裹标识符，内部的双引号写成两个。
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// quoteLiteral 返回字符串字面量：单引号写成两个；含反斜杠时改用 E'...' 并把反斜杠写成两个，
// 这样不管 standard_conforming_strings 是什么都不会被转义。
func quoteLiteral(s string) string {
	s = strings.ReplaceAll(s, `'`, `''`)
	if strings.Contains(s, `\`) {
		return `E'` + strings.ReplaceAll(s, `\`, `\\`) + `'`
	}
	return `'` + s + `'`
}
