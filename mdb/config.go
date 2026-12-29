package mdb

import (
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Config 按分组名、连接名两级组织连接池配置。
type Config map[string]map[string]ConnConfig

// ConnConfig 配置一个连接池。时长单位为秒，没有另外说明时，数值为零沿用 database/sql 默认值。
type ConnConfig struct {
	// Driver 是通过 Register 注册的驱动名。
	Driver string `mapstructure:"driver"`
	// DSN 是连接串，可能含有密码。
	DSN string `mapstructure:"dsn"`
	// MaxIdleConns 限制空闲连接数。
	MaxIdleConns int `mapstructure:"max_idle_conns"`
	// MaxOpenConns 限制打开的连接数。
	MaxOpenConns int `mapstructure:"max_open_conns"`
	// ConnMaxLifetime 限制连接寿命。
	ConnMaxLifetime int `mapstructure:"conn_max_lifetime"`
	// ConnMaxIdleTime 限制空闲时长。
	ConnMaxIdleTime int `mapstructure:"conn_max_idle_time"`
	// OpenTimeout 限制打开连接池时等待数据库应答的时间，为零时是 10 秒。
	OpenTimeout int `mapstructure:"open_timeout"`
}

const defaultOpenTimeout = 10 * time.Second

func (cfg ConnConfig) openTimeout() time.Duration {
	if cfg.OpenTimeout <= 0 { // 负数由 validate 报错
		return defaultOpenTimeout
	}
	return time.Duration(cfg.OpenTimeout) * time.Second
}

type key struct{ group, name string }

// String 返回点号分隔的连接分组名和连接名。
func (k key) String() string { return k.group + "." + k.name }

// Validate 汇总配置错误，不打开连接池。
func (cfg Config) Validate() error {
	var errs []error
	for _, group := range slices.Sorted(maps.Keys(cfg)) {
		for _, name := range slices.Sorted(maps.Keys(cfg[group])) {
			errs = append(errs, cfg[group][name].validate(key{group, name}))
		}
	}
	return errors.Join(errs...)
}

func (cfg ConnConfig) validate(k key) error {
	switch {
	case strings.TrimSpace(k.group) == "" || strings.TrimSpace(k.name) == "":
		return fmt.Errorf("database.%s: group and connection names are required", k)
	case lookupDriver(cfg.Driver) == nil:
		return fmt.Errorf("database.%s.driver: %w %q", k, ErrUnknownDriver, cfg.Driver)
	case strings.TrimSpace(cfg.DSN) == "":
		return fmt.Errorf("database.%s.dsn: required", k)
	case cfg.Driver != "mysql" && !validURL(cfg.DSN): // MySQL 的连接串不是 URL
		return fmt.Errorf("database.%s.dsn: not a valid URL, percent-encode special characters in the user name and password "+
			"(@ as %%40, / as %%2F, ? as %%3F, # as %%23, %% as %%25)", k)
	case min(cfg.MaxIdleConns, cfg.MaxOpenConns, cfg.ConnMaxLifetime, cfg.ConnMaxIdleTime, cfg.OpenTimeout) < 0:
		return fmt.Errorf("database.%s: pool limits and open_timeout must not be negative", k)
	}
	return nil
}

// urlRe 匹配 URL 形式的连接串，如 postgres://……；file: 是 SQLite 的文件路径，不算。
var urlRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*://`)

// validURL 报告 URL 形式的 dsn 能不能解析，其他形式总是返回 true。
// 密码里没转义的 / ? # 会让 URL 提前断开，剩下的密码、@ 和主机名落到路径、查询参数或片段里，url.Parse 有时不报错，所以也检查这一种。
// 错误里不带 url.Parse 的原因：里面有密码。
func validURL(dsn string) bool {
	if !urlRe.MatchString(dsn) || strings.HasPrefix(dsn, "file:") {
		return true
	}
	u, err := url.Parse(dsn)
	if err != nil {
		return false
	}
	param, _, _ := strings.Cut(u.RawQuery, "=") // 参数的值里可以有 @
	return !strings.Contains(u.EscapedPath()+param+u.EscapedFragment(), "@")
}
