package app

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mredis"
	"github.com/qq1060656096/drugox/mtenant"
)

// ErrUnknownSection 表示配置文件里有既不是核心段、也不是模块名的顶层段，通常是段名拼错了。
var ErrUnknownSection = errors.New("app: unknown config section")

// 应用运行环境，写在配置的 app.env 里。
const (
	EnvDev  = "dev"
	EnvTest = "test"
	EnvProd = "prod"
)

// coreSections 是 app 认识的顶层配置段，其他顶层段必须是模块名。
var coreSections = []string{"app", "http", "log", "lang", "tenant", "database", "redis", "cache", "queue"}

// appConfig 是 app 段：应用名和运行环境。
type appConfig struct {
	// Name 是应用名，必填。
	Name string `mapstructure:"name"`
	// Env 是运行环境：dev、test、prod，默认 prod。
	Env string `mapstructure:"env"`
}

// Validate 校验 app 段：name 必填，env 只能是 dev、test、prod。
func (c appConfig) Validate() error {
	var errs []error
	if c.Name == "" {
		errs = append(errs, errors.New("app.name: required"))
	}
	if !slices.Contains([]string{EnvDev, EnvTest, EnvProd}, c.Env) {
		errs = append(errs, fmt.Errorf("app.env: invalid env %q, must be dev, test or prod", c.Env))
	}
	return errors.Join(errs...)
}

// HTTPConfig 是 http 段：HTTP 服务的监听地址和各项超时，没配的字段用默认值（见各字段说明）。
type HTTPConfig struct {
	// Addr 是监听地址，默认 :8080。
	Addr string `mapstructure:"addr"`
	// ReadHeaderTimeout 是读取请求头的超时时间，默认 10s，0 表示不限制。
	ReadHeaderTimeout time.Duration `mapstructure:"read_header_timeout"`
	// ReadTimeout 是读取整个请求的超时时间，默认 30s，0 表示不限制。
	ReadTimeout time.Duration `mapstructure:"read_timeout"`
	// WriteTimeout 是写响应的超时时间，默认 30s，0 表示不限制。
	WriteTimeout time.Duration `mapstructure:"write_timeout"`
	// IdleTimeout 是 keep-alive 连接的空闲超时时间，默认 120s，0 表示不限制。
	IdleTimeout time.Duration `mapstructure:"idle_timeout"`
	// ShutdownTimeout 是优雅关闭最多等待的时间，默认 30s，必须大于 0。
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	// RequestTimeout 大于 0 时给每个请求的 ctx 设置截止时间（mhttpx.Timeout），默认 0 不设置。
	RequestTimeout time.Duration `mapstructure:"request_timeout"`
}

// defaultHTTPConfig 返回 http 段的默认值。
func defaultHTTPConfig() HTTPConfig {
	return HTTPConfig{
		Addr:              ":8080",
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
		ShutdownTimeout:   30 * time.Second,
	}
}

// Validate 校验 http 段：addr 必填，超时不能为负，shutdown_timeout 必须大于 0。
// 所有错误用 errors.Join 一次返回。
func (c HTTPConfig) Validate() error {
	var errs []error
	if c.Addr == "" {
		errs = append(errs, errors.New("http.addr: required"))
	}
	for _, f := range []struct {
		key string
		d   time.Duration
	}{
		{"read_header_timeout", c.ReadHeaderTimeout},
		{"read_timeout", c.ReadTimeout},
		{"write_timeout", c.WriteTimeout},
		{"idle_timeout", c.IdleTimeout},
		{"request_timeout", c.RequestTimeout},
	} {
		if f.d < 0 {
			errs = append(errs, fmt.Errorf("http.%s: must not be negative", f.key))
		}
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("http.shutdown_timeout: must be positive"))
	}
	return errors.Join(errs...)
}

// settings 是解码并校验好的各核心段。可选段没配时对应字段为 nil。
type settings struct {
	app      appConfig
	http     HTTPConfig
	log      mlog.Config
	lang     mlang.Config
	tenant   *mtenant.Config
	database mdb.Config
	redis    mredis.Config
	cache    *mcache.Config
	queue    *mqueue.Config
}

// loadSettings 检查顶层段名，解码各核心段并校验，解码错误和校验错误一次全部返回。
func loadSettings(src *mconfig.Source, modules []Module) (*settings, error) {
	var errs []error
	for _, key := range src.Keys() {
		if !slices.Contains(coreSections, key) && !slices.ContainsFunc(modules, func(m Module) bool { return m.Name == key }) {
			errs = append(errs, fmt.Errorf("%w %q", ErrUnknownSection, key))
		}
	}

	// 先填默认值再解码，段不存在时保持默认值；解码失败的段不再校验
	s := &settings{app: appConfig{Env: EnvProd}, http: defaultHTTPConfig()}
	var vs []mconfig.Validator
	decode := func(key string, out any) bool {
		if err := src.Decode(key, out); err != nil {
			errs = append(errs, err)
			return false
		}
		return true
	}
	if !src.Has("app") {
		errs = append(errs, errors.New("app: section is required"))
	} else if decode("app", &s.app) {
		vs = append(vs, s.app)
	}
	if decode("http", &s.http) {
		vs = append(vs, s.http)
	}
	if decode("log", &s.log) {
		if len(s.log.Outputs) == 0 { // 没配输出时打到控制台
			s.log.Outputs = []mlog.OutputConfig{{Driver: "console"}}
		}
		vs = append(vs, s.log)
	}
	if decode("lang", &s.lang) {
		vs = append(vs, s.lang)
	}
	if src.Has("tenant") {
		s.tenant = new(mtenant.Config)
		if decode("tenant", s.tenant) {
			vs = append(vs, s.tenant)
		}
	}
	if decode("database", &s.database) {
		vs = append(vs, s.database)
	}
	if decode("redis", &s.redis) {
		vs = append(vs, s.redis)
	}
	if src.Has("cache") {
		s.cache = new(mcache.Config)
		if decode("cache", s.cache) {
			vs = append(vs, s.cache)
		}
	}
	if src.Has("queue") {
		s.queue = new(mqueue.Config)
		if decode("queue", s.queue) {
			vs = append(vs, s.queue)
		}
	}

	if err := errors.Join(append(errs, mconfig.Validate(vs...))...); err != nil {
		return nil, err
	}
	return s, nil
}
