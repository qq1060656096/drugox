package idb

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/go-sql-driver/mysql"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mvalid"
)

// BusinessConfig 是 tenants.business 的公共连接参数。地址和库名只从公共库读取。
type BusinessConfig struct {
	// Driver 是业务库驱动，留空时只使用已配置的直连。
	Driver string `mapstructure:"driver"`
	// Username 是业务库账号。
	Username string `mapstructure:"username"`
	// Password 是业务库密码。
	Password string `mapstructure:"password"`
	// Database 是 PostgreSQL 的数据库名或 Oracle 的服务名。
	Database string `mapstructure:"database"`
	// Directory 是 SQLite 业务库文件所在的目录。
	Directory string `mapstructure:"directory"`
	// MaxIdleConns 是每个业务库的最大空闲连接数。
	MaxIdleConns int `mapstructure:"max_idle_conns"`
	// MaxOpenConns 是每个业务库的最大连接数。
	MaxOpenConns int `mapstructure:"max_open_conns"`
	// ConnMaxLifetime 是连接的最大生命周期，单位为秒。
	ConnMaxLifetime int `mapstructure:"conn_max_lifetime"`
	// ConnMaxIdleTime 是连接的最大空闲时间，单位为秒。
	ConnMaxIdleTime int `mapstructure:"conn_max_idle_time"`
	// Options 是驱动的连接参数，如 tls=true。
	Options string `mapstructure:"options"`
}

// Validate 检查公共参数，不连接业务库。
func (c BusinessConfig) Validate() error {
	if min(c.MaxOpenConns, c.MaxIdleConns, c.ConnMaxLifetime, c.ConnMaxIdleTime) < 0 {
		return errors.New("tenants.business: pool limits must not be negative")
	}
	switch c.Driver {
	case "":
		if c != (BusinessConfig{}) {
			return errors.New("tenants.business.driver: required")
		}
		return nil
	case "sqlite":
		if c.Directory == "" {
			return errors.New("tenants.business.directory: required")
		}
		return nil
	case "postgres", "oracle":
		if c.Database == "" {
			return errors.New("tenants.business.database: required")
		}
	case "mysql", "sqlserver":
	default:
		return errors.New("tenants.business.driver: unsupported driver")
	}
	if strings.TrimSpace(c.Username) == "" || c.Password == "" {
		return errors.New("tenants.business: username and password are required")
	}
	if _, err := url.ParseQuery(c.Options); err != nil {
		return errors.New("tenants.business.options: invalid query string")
	}
	return nil
}

// sqliteName 限制动态生成的文件名，不能越出业务库目录或指向公共库和队列库。
var sqliteName = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_-]{0,63}$`)

// connectionConfig 只生成连接配置，不开池。登记表里的内容不得改变连接参数或凭据。
func (c BusinessConfig) connectionConfig(name, host string, port int) (mdb.ConnConfig, error) {
	if name == "" || strings.ContainsRune(name, 0) || len([]rune(name)) > 64 || c.Validate() != nil {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	if c.Driver == "sqlite" {
		if host != "" || port != 0 || !sqliteName.MatchString(name) || strings.EqualFold(name, "app") || strings.EqualFold(name, "queue") {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		return mdb.ConnConfig{Driver: "sqlite", DSN: filepath.Join(c.Directory, name+".db") + "?_journal_mode=WAL&_busy_timeout=5000&_txlock=immediate", MaxOpenConns: 1}, nil
	}
	if c.Driver == "" || port < 1 || port > 65535 || mvalid.Validator().Var(host, "required,max=253,ip|hostname_rfc1123") != nil {
		return mdb.ConnConfig{}, ErrDatabaseNotConfigured
	}
	addr := net.JoinHostPort(host, strconv.Itoa(port))
	cfg := mdb.ConnConfig{
		Driver:          c.Driver,
		MaxOpenConns:    c.MaxOpenConns,
		MaxIdleConns:    c.MaxIdleConns,
		ConnMaxLifetime: c.ConnMaxLifetime,
		ConnMaxIdleTime: c.ConnMaxIdleTime,
	}
	if c.Driver == "mysql" {
		d, err := mysql.ParseDSN("tcp(" + addr + ")/?" + c.Options)
		if err != nil {
			return mdb.ConnConfig{}, ErrDatabaseNotConfigured
		}
		d.User, d.Passwd, d.DBName = c.Username, c.Password, name
		d.ParseTime, d.Loc = true, time.UTC
		cfg.DSN = d.FormatDSN()
		return cfg, nil
	}
	u := url.URL{Scheme: c.Driver, User: url.UserPassword(c.Username, c.Password), Host: addr, Path: c.Database}
	q, _ := url.ParseQuery(c.Options)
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
		q.Set("standaloneConnection", "1")
	case "sqlserver":
		q.Set("database", name)
	}
	u.RawQuery = q.Encode()
	cfg.DSN = u.String()
	return cfg, nil
}

// Configured 检查登记信息能否用来选库，不在注册事务中访问业务库。
func (c BusinessConfig) Configured(dbs *mdb.Manager, name, host string, port int) bool {
	if host == "" && port == 0 {
		if _, err := dbs.Conn(BusinessGroup, name); err == nil {
			return true
		}
	}
	_, err := c.connectionConfig(name, host, port)
	return err == nil
}

// businessConn 每个业务库只开一个池。地址在登记时确定，不能用同名登记替换已有库。
func (c BusinessConfig) businessConn(dbs *mdb.Manager, name, host string, port int) (*mdb.Connection, error) {
	conn, err := dbs.Conn(BusinessGroup, name)
	if !errors.Is(err, mdb.ErrConnNotFound) {
		return conn, err
	}
	cfg, err := c.connectionConfig(name, host, port)
	if err != nil {
		return nil, err
	}
	conn, err = dbs.AddConn(BusinessGroup, name, cfg)
	if errors.Is(err, mdb.ErrConnExists) {
		return dbs.Conn(BusinessGroup, name)
	}
	return conn, err
}

// LoadConnections 在迁移进程里按登记表打开业务库。只迁一个库时不访问其他业务库。
func (c BusinessConfig) LoadConnections(ctx context.Context, dbs *mdb.Manager, name string) error {
	public, err := dbs.Default()
	if err != nil {
		return err
	}
	db := public.DB().WithContext(ctx)
	// 首次建库或旧项目尚未补齐地址列时，先跳过业务库。
	table, column := "business_database", "host"
	if db.Name() == "oracle" {
		// Oracle 数据字典中不带引号的标识符用大写。
		table, column = "BUSINESS_DATABASE", "HOST"
	}
	if !db.Migrator().HasColumn(table, column) {
		return nil
	}
	var entries []struct {
		Name, Host string
		Port       int
	}
	query := db.Table("business_database").Select("name", "host", "port").Order("name")
	if name != "" {
		query = query.Where("name = ?", name)
	}
	if err := query.Find(&entries).Error; err != nil {
		return fmt.Errorf("idb: list business databases: %w", err)
	}
	for _, d := range entries {
		if _, err := c.businessConn(dbs, d.Name, d.Host, d.Port); err != nil {
			return fmt.Errorf("idb: open business database %q: %w", d.Name, err)
		}
	}
	return nil
}
