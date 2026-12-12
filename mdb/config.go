package mdb

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
)

var (
	// ErrGroupNotFound 表示分组不存在。
	ErrGroupNotFound = errors.New("mdb: group not found")
	// ErrConnNotFound 表示分组里没有这个连接。
	ErrConnNotFound = errors.New("mdb: connection not found")
	// ErrDatabaseNotFound 表示库名不在分组的白名单（db_names 和 AddDatabase 注册的库）里。
	ErrDatabaseNotFound = errors.New("mdb: database not found")
	// ErrDuplicateDatabase 表示同一个分组里同一个库名注册了两次。
	ErrDuplicateDatabase = errors.New("mdb: duplicate database")
	// ErrInvalidName 表示分组名、连接名或库名不合法。
	ErrInvalidName = errors.New("mdb: invalid name")
	// ErrUnknownDriver 表示连接使用的驱动没有注册。
	ErrUnknownDriver = errors.New("mdb: unknown driver")
)

// maxDatabaseNameLen 是库名的最大长度（MySQL 标识符最长 64 个字符）。
const maxDatabaseNameLen = 64

var (
	// keyNameRE 匹配合法的分组名、连接名。
	keyNameRE = regexp.MustCompile(`^[a-z0-9_]+$`)
	// databaseNameRE 匹配合法的库名。
	databaseNameRE = regexp.MustCompile(`^[A-Za-z0-9_]+$`)
)

// Config 是数据库配置：分组名 → 连接名 → 连接配置。
// 分组名和连接名都由使用者决定，框架不预设任何名字。
type Config map[string]map[string]ConnConfig

// ConnConfig 是一个连接（一个连接池）的配置。
// 数值为 0 时使用 database/sql 的默认值：最多 2 个空闲连接，打开的连接数和连接寿命都不限制。
type ConnConfig struct {
	// Driver 是驱动名，如 mysql。
	Driver string `mapstructure:"driver"`
	// DSN 是连接串。配了 DBNames 时通常不带库名。
	DSN string `mapstructure:"dsn"`
	// MaxIdleConns 是最大空闲连接数。
	MaxIdleConns int `mapstructure:"max_idle_conns"`
	// MaxOpenConns 是最大打开连接数，是整个连接池（同一实例上所有库共用）的上限。
	MaxOpenConns int `mapstructure:"max_open_conns"`
	// ConnMaxLifetime 是连接最大生命周期，单位秒。
	ConnMaxLifetime int `mapstructure:"conn_max_lifetime"`
	// ConnMaxIdleTime 是连接最大空闲时间，单位秒。
	ConnMaxIdleTime int `mapstructure:"conn_max_idle_time"`
	// DBNames 是这个连接上可以用 Use 切换到的库。
	DBNames []string `mapstructure:"db_names"`
}

// Validate 校验配置：分组名、连接名只能是小写字母、数字、下划线；
// 库名只能是字母、数字、下划线，最长 64；同一分组内一个库名只能出现一次；
// dsn、driver 必填且驱动已注册；数值不能为负；配了 db_names 的连接，驱动要支持切库并接受这些库名。
// 所有错误用 errors.Join 一次返回，每条错误都带配置路径，如 database.business.cluster_1.dsn: required。
func (c Config) Validate() error {
	var errs []error
	for _, g := range slices.Sorted(maps.Keys(c)) {
		if !keyNameRE.MatchString(g) {
			errs = append(errs, fmt.Errorf("database.%s: %w", g, ErrInvalidName))
		}
		seen := make(map[string]string) // 库名 → 第一次出现的连接名
		for _, name := range slices.Sorted(maps.Keys(c[g])) {
			path := "database." + g + "." + name
			if !keyNameRE.MatchString(name) {
				errs = append(errs, fmt.Errorf("%s: %w", path, ErrInvalidName))
			}
			cc := c[g][name]
			errs = append(errs, cc.validate(path)...)
			d, hasDriver := lookupDriver(cc.Driver)
			for i, db := range cc.DBNames {
				if !validDatabaseName(db) {
					errs = append(errs, fmt.Errorf("%s.db_names[%d]: %w %q", path, i, ErrInvalidName, db))
					continue
				}
				if hasDriver {
					if err := checkUse(d, cc.Driver, db); errors.Is(err, ErrUseNotSupported) {
						errs = append(errs, fmt.Errorf("%s.db_names: %w", path, err))
						break // 驱动不支持切库，只报一次
					} else if err != nil {
						errs = append(errs, fmt.Errorf("%s.db_names[%d]: %w", path, i, err))
						continue
					}
				}
				if first, dup := seen[db]; dup {
					errs = append(errs, fmt.Errorf("%s.db_names[%d]: %w %q (already in %s)", path, i, ErrDuplicateDatabase, db, first))
					continue
				}
				seen[db] = name
			}
		}
	}
	return errors.Join(errs...)
}

// validate 校验单个连接的驱动、DSN 和数值，path 是这个连接的配置路径。
func (cc ConnConfig) validate(path string) []error {
	var errs []error
	if cc.Driver == "" {
		errs = append(errs, fmt.Errorf("%s.driver: required", path))
	} else if _, ok := lookupDriver(cc.Driver); !ok {
		errs = append(errs, fmt.Errorf("%s.driver: %w %q", path, ErrUnknownDriver, cc.Driver))
	}
	if cc.DSN == "" {
		errs = append(errs, fmt.Errorf("%s.dsn: required", path))
	}
	for _, f := range []struct {
		key   string
		value int
	}{
		{"max_idle_conns", cc.MaxIdleConns},
		{"max_open_conns", cc.MaxOpenConns},
		{"conn_max_lifetime", cc.ConnMaxLifetime},
		{"conn_max_idle_time", cc.ConnMaxIdleTime},
	} {
		if f.value < 0 {
			errs = append(errs, fmt.Errorf("%s.%s: must not be negative", path, f.key))
		}
	}
	return errs
}

// validDatabaseName 判断库名是否合法：只有字母、数字、下划线，长度 1 到 64。
func validDatabaseName(name string) bool {
	return len(name) <= maxDatabaseNameLen && databaseNameRE.MatchString(name)
}
