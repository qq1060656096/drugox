package mredis

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/redis/go-redis/v9"
)

// Config 是 Redis 配置：客户端名 → 客户端配置。客户端名由使用者决定，如 default。
type Config map[string]ClientConfig

// ClientConfig 是一个 Redis 客户端的配置。
// Addrs 只有一个地址时是单机；有多个地址时是集群；配了 MasterName 时是哨兵，Addrs 是哨兵的地址。
// 数值为 0 时使用 go-redis 的默认值。
type ClientConfig struct {
	// Addrs 是 host:port 地址列表，至少一个。
	Addrs []string `mapstructure:"addrs"`
	// Username 是 ACL 用户名，可选。
	Username string `mapstructure:"username"`
	// Password 是密码，可选。
	Password string `mapstructure:"password"`
	// DB 是连上后选择的库编号，集群模式下不起作用。
	DB int `mapstructure:"db"`
	// MasterName 是哨兵模式下的主节点名，配了就是哨兵模式。
	MasterName string `mapstructure:"master_name"`
	// PoolSize 是每个节点的最大连接数，0 时为 GOMAXPROCS 的 10 倍。
	PoolSize int `mapstructure:"pool_size"`
	// MinIdleConns 是每个节点保持的最少空闲连接数。
	MinIdleConns int `mapstructure:"min_idle_conns"`
	// DialTimeout 是建立连接的超时时间，0 时为 5s。
	DialTimeout time.Duration `mapstructure:"dial_timeout"`
	// ReadTimeout 是读超时，0 时为 5s。
	ReadTimeout time.Duration `mapstructure:"read_timeout"`
	// WriteTimeout 是写超时，0 时和 ReadTimeout 相同。
	WriteTimeout time.Duration `mapstructure:"write_timeout"`
}

// Validate 校验配置：每个客户端至少一个地址且地址不能为空字符串，数值和时间不能为负。
// 所有错误用 errors.Join 一次返回，每条错误都带配置路径，如 redis.default.addrs: required。
func (c Config) Validate() error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(c)) {
		errs = append(errs, c[name].validate("redis."+name)...)
	}
	return errors.Join(errs...)
}

// validate 校验单个客户端的配置，path 是这个客户端的配置路径。
func (cc ClientConfig) validate(path string) []error {
	var errs []error
	if len(cc.Addrs) == 0 {
		errs = append(errs, fmt.Errorf("%s.addrs: required", path))
	}
	for i, addr := range cc.Addrs {
		if addr == "" {
			errs = append(errs, fmt.Errorf("%s.addrs[%d]: must not be empty", path, i))
		}
	}
	for _, f := range []struct {
		key      string
		negative bool
	}{
		{"db", cc.DB < 0},
		{"pool_size", cc.PoolSize < 0},
		{"min_idle_conns", cc.MinIdleConns < 0},
		{"dial_timeout", cc.DialTimeout < 0},
		{"read_timeout", cc.ReadTimeout < 0},
		{"write_timeout", cc.WriteTimeout < 0},
	} {
		if f.negative {
			errs = append(errs, fmt.Errorf("%s.%s: must not be negative", path, f.key))
		}
	}
	return errs
}

// options 转换成 go-redis 的 UniversalOptions。
//
// 打开 ContextTimeoutEnabled：go-redis 默认只按读写超时设连接的期限，ctx 的期限更早时也要等到读写超时，
// Redis 不响应时健康检查会被拖到 read_timeout 之后才返回。
func (cc ClientConfig) options() *redis.UniversalOptions {
	return &redis.UniversalOptions{
		Addrs:        slices.Clone(cc.Addrs),
		Username:     cc.Username,
		Password:     cc.Password,
		DB:           cc.DB,
		MasterName:   cc.MasterName,
		PoolSize:     cc.PoolSize,
		MinIdleConns: cc.MinIdleConns,
		DialTimeout:  cc.DialTimeout,
		ReadTimeout:  cc.ReadTimeout,
		WriteTimeout: cc.WriteTimeout,

		ContextTimeoutEnabled: true,
	}
}
