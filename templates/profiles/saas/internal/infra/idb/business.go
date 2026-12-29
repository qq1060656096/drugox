package idb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/go-sql-driver/mysql"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mvalid"
)

// BusinessConfig 使用 mdb 的标准连接配置。扩库只替换 DSN 中的库名和地址。
type BusinessConfig mdb.ConnConfig

type address struct {
	Name, Host string
	Port       int
}

// PrepareConnections 将默认业务库留到公共库可用后再打开，避免切库后重启时先连接旧地址。
func PrepareConnections(dbs mdb.Config) error {
	group := dbs[BusinessGroup]
	cfg, ok := group["default"]
	if !ok {
		return nil
	}
	first, err := BusinessConfig(cfg).defaultAddress()
	if err != nil {
		return err
	}
	if first.Name != "default" {
		if _, exists := group[first.Name]; exists {
			return errors.New("database.business.default.dsn: duplicate business connection")
		}
	}
	delete(group, "default")
	if len(group) == 0 {
		delete(dbs, BusinessGroup)
	}
	return nil
}

var errInvalidDSN = errors.New("database.business.default.dsn: invalid business database connection string")

// defaultAddress 提取登记前使用的真实库名和地址。驱动的解析错误可能携带密码，不能直接返回。
func (c BusinessConfig) defaultAddress() (address, error) {
	var a address
	var port string
	switch c.Driver {
	case "sqlite":
		file, _, _ := strings.Cut(c.DSN, "?")
		if !strings.HasSuffix(file, ".db") {
			return address{}, errInvalidDSN
		}
		a.Name = strings.TrimSuffix(filepath.Base(file), ".db")
	case "mysql":
		d, err := mysql.ParseDSN(c.DSN)
		if err != nil || d.Net != "tcp" || d.User == "" || d.Passwd == "" {
			return address{}, errInvalidDSN
		}
		a.Name = d.DBName
		a.Host, port, err = net.SplitHostPort(d.Addr)
		if err != nil {
			return address{}, errInvalidDSN
		}
	case "postgres", "oracle", "sqlserver":
		u, err := url.Parse(c.DSN)
		if err != nil || (u.Scheme != c.Driver && (c.Driver != "postgres" || u.Scheme != "postgresql")) || u.User.Username() == "" || u.Fragment != "" {
			return address{}, errInvalidDSN
		}
		if p, _ := u.User.Password(); p == "" {
			return address{}, errInvalidDSN
		}
		a.Host, port = u.Hostname(), u.Port()
		q, err := url.ParseQuery(u.RawQuery)
		if err != nil {
			return address{}, errInvalidDSN
		}
		switch c.Driver {
		case "postgres":
			if strings.Trim(u.Path, "/") == "" || len(q["search_path"]) != 1 {
				return address{}, errInvalidDSN
			}
			a.Name = q.Get("search_path")
			if strings.Contains(a.Name, ",") {
				return address{}, errInvalidDSN
			}
		case "oracle":
			if strings.Trim(u.Path, "/") == "" || len(q["alterSession"]) != 1 {
				return address{}, errInvalidDSN
			}
			key, value, ok := strings.Cut(q.Get("alterSession"), "=")
			if !ok || !strings.EqualFold(key, "CURRENT_SCHEMA") {
				return address{}, errInvalidDSN
			}
			a.Name = value
		case "sqlserver":
			if len(q["database"]) != 1 {
				return address{}, errInvalidDSN
			}
			a.Name = q.Get("database")
		}
		if c.Driver != "sqlserver" && len(a.Name) >= 2 && strings.HasPrefix(a.Name, `"`) && strings.HasSuffix(a.Name, `"`) {
			a.Name = strings.ReplaceAll(a.Name[1:len(a.Name)-1], `""`, `"`)
		}
	default:
		return address{}, errInvalidDSN
	}
	if c.Driver != "sqlite" {
		n, err := strconv.Atoi(port)
		if err != nil {
			return address{}, errInvalidDSN
		}
		a.Port = n
	}
	if _, err := c.connectionConfig(a.Name, a.Host, a.Port); err != nil {
		return address{}, errInvalidDSN
	}
	return a, nil
}

// sqliteName 限制动态生成的文件名，不能越出业务库目录或指向公共库和队列库。
var sqliteName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$`)

// connectionConfig 复制默认连接的池参数和 DSN。地址和库名不能改变凭据或驱动参数。
func (c BusinessConfig) connectionConfig(name, host string, port int) (mdb.ConnConfig, error) {
	if strings.TrimSpace(name) == "" || strings.ContainsRune(name, 0) || len([]rune(name)) > 64 || c.DSN == "" {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	cfg := mdb.ConnConfig(c)
	if c.Driver == "sqlite" {
		if host != "" || port != 0 || !sqliteName.MatchString(name) || strings.EqualFold(name, "app") || strings.EqualFold(name, "queue") {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		file, options, hasOptions := strings.Cut(c.DSN, "?")
		cfg.DSN = filepath.Join(filepath.Dir(file), name+".db")
		if hasOptions {
			cfg.DSN += "?" + options
		}
		return cfg, nil
	}
	if port < 1 || port > 65535 || mvalid.Validator().Var(host, "required,max=253,ip|hostname_rfc1123") != nil {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	if c.Driver == "mysql" {
		d, err := mysql.ParseDSN(c.DSN)
		if err != nil || d.Net != "tcp" {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		d.Addr, d.DBName = addr, name
		cfg.DSN = d.FormatDSN()
		return cfg, nil
	}
	u, err := url.Parse(c.DSN)
	if err != nil {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	u.Host = addr
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	switch c.Driver {
	case "postgres":
		if len(name) > 63 {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		q.Set("search_path", `"`+strings.ReplaceAll(name, `"`, `""`)+`"`)
	case "oracle":
		if strings.Contains(name, `"`) {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		q.Set("alterSession", `CURRENT_SCHEMA="`+strings.ToUpper(name)+`"`)
	case "sqlserver":
		q.Set("database", name)
	default:
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	u.RawQuery = q.Encode()
	cfg.DSN = u.String()
	return cfg, nil
}

// Configured 检查登记信息能否用来选库，不在注册事务中访问业务库。
func (c BusinessConfig) Configured(dbs *mdb.Manager, name, host string, port int) bool {
	_, err := c.poolConfig(dbs, name, host, port)
	return err == nil
}

// poolConfig 给已有直连返回零值配置，动态连接按本次查到的地址生成配置。
func (c BusinessConfig) poolConfig(dbs *mdb.Manager, name, host string, port int) (mdb.ConnConfig, error) {
	if c.Driver == "" || (host == "" && port == 0) {
		// 零值配置只查找已有的池，不会开池，因此不需要调用方的 ctx。
		_, release, err := dbs.AcquireConn(context.Background(), BusinessGroup, name, mdb.ConnConfig{})
		if err == nil {
			release()
			return mdb.ConnConfig{}, nil
		}
		if !errors.Is(err, mdb.ErrConnNotFound) {
			return mdb.ConnConfig{}, err
		}
	}
	return c.connectionConfig(name, host, port)
}

// OpenDefaultConnection 只打开默认业务库，不改变登记和新租户分配状态。
func (c BusinessConfig) OpenDefaultConnection(ctx context.Context, dbs *mdb.Manager) error {
	if c.Driver == "" {
		return nil
	}
	first, err := c.defaultAddress()
	if err != nil {
		return err
	}
	entries, err := registeredDatabases(ctx, dbs, first.Name, first)
	if err != nil {
		return err
	}
	for _, d := range entries {
		cfg, err := c.poolConfig(dbs, d.Name, d.Host, d.Port)
		if err != nil {
			return fmt.Errorf("idb: configure business database %q: %w", d.Name, err)
		}
		_, release, err := dbs.AcquireConn(ctx, BusinessGroup, d.Name, cfg)
		if err != nil {
			return fmt.Errorf("idb: open business database %q: %w", d.Name, err)
		}
		release()
	}
	return nil
}

// MigrationConnections 返回迁移要连接的默认业务库和已登记的业务库，指定库名时只返回该库。它只读登记表，不连接业务库：
// 迁移命令自己打开返回的连接，一个打不开也能列出其他库。business 是配置里的 database.business，default 以外的是直连，
// 登记时没写地址的库用同名的直连，不用返回。
func MigrationConnections(ctx context.Context, dbs *mdb.Manager, business map[string]mdb.ConnConfig, name string) (map[string]mdb.ConnConfig, error) {
	c := BusinessConfig(business["default"])
	var first address
	if c.Driver != "" {
		var err error
		first, err = c.defaultAddress()
		if err != nil {
			return nil, err
		}
	}
	entries, err := registeredDatabases(ctx, dbs, name, first)
	if err != nil {
		return nil, err
	}
	conns := make(map[string]mdb.ConnConfig, len(entries))
	for _, d := range entries {
		if _, direct := business[d.Name]; direct && d.Name != "default" && (c.Driver == "" || (d.Host == "" && d.Port == 0)) {
			continue
		}
		cfg, err := c.connectionConfig(d.Name, d.Host, d.Port)
		if err != nil {
			return nil, fmt.Errorf("idb: configure business database %q: %w", d.Name, err)
		}
		conns[d.Name] = cfg
	}
	return conns, nil
}

// registeredDatabases 从公共库查已登记的业务库，再加上还没登记的默认业务库 first。指定库名时只返回该库。
func registeredDatabases(ctx context.Context, dbs *mdb.Manager, name string, first address) ([]address, error) {
	public, err := dbs.Default()
	if err != nil {
		return nil, err
	}
	db := public.DB().WithContext(ctx)
	var entries []address
	table, column := "business_database", "host"
	if db.Name() == "oracle" {
		// Oracle 数据字典中不带引号的标识符用大写。
		table, column = "BUSINESS_DATABASE", "HOST"
	}
	hasRegistry := db.Migrator().HasColumn(table, column)
	if !hasRegistry {
		// HasColumn 无法区分未建表和查询失败。只有确认表不存在时才可以使用初始地址。
		tables, err := db.Migrator().GetTables()
		if err != nil {
			return nil, fmt.Errorf("idb: check business database registry: %w", err)
		}
		hasRegistry = slices.Contains(tables, table)
	}
	if hasRegistry {
		query := db.Table("business_database").Select("name", "host", "port").Order("name")
		if name != "" {
			query = query.Where("name = ?", name)
		}
		if err := query.Find(&entries).Error; err != nil {
			return nil, fmt.Errorf("idb: list business databases: %w", err)
		}
	}
	// 首次迁移时登记表还不存在，默认连接也能独立建表。登记后绝不回退到配置地址。
	includeDefault := first.Name != "" && (name == "" || name == first.Name)
	if includeDefault && !slices.ContainsFunc(entries, func(d address) bool { return d.Name == first.Name }) {
		entries = append(entries, first)
	}
	return entries, nil
}
