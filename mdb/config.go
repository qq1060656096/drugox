package mdb

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Config 按分组名、连接名两级组织连接池配置。
type Config map[string]map[string]ConnConfig

// ConnConfig 配置一个连接池。时长单位为秒，数值为零时沿用 database/sql 默认值。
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
	case min(cfg.MaxIdleConns, cfg.MaxOpenConns, cfg.ConnMaxLifetime, cfg.ConnMaxIdleTime) < 0:
		return fmt.Errorf("database.%s: pool limits must not be negative", k)
	}
	return nil
}
