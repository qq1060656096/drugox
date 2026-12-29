package app

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
)

// TestPrepareConnections 检查启动列表只在标准解码和校验后调整，原始配置仍保留。
func TestPrepareConnections(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t)+"database:\n  dynamic:\n    default: {driver: sqlite, dsn: tenant.db}\n")
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv}
	opts.PrepareConnections = func(dbs mdb.Config) error {
		require.Equal(t, "tenant.db", dbs["dynamic"]["default"].DSN)
		delete(dbs, "dynamic")
		return nil
	}
	src, settings, err := loadConfig(opts)
	require.NoError(t, err)
	assert.True(t, src.Has("database.dynamic.default.dsn"))
	assert.NotContains(t, settings.database, "dynamic")
	opts.PrepareConnections = func(mdb.Config) error { return assert.AnError }
	_, _, err = loadConfig(opts)
	require.ErrorIs(t, err, assert.AnError)
	opts.ConfigFile, opts.EnvFile = writeConfig(t, baseConfig(t)+"database:\n  dynamic:\n    default: {driver: sqlite}\n")
	_, _, err = loadConfig(opts)
	require.ErrorContains(t, err, "database.dynamic.default.dsn: required")
}

func TestLoadSettingsErrors(t *testing.T) {
	tests := []struct {
		name    string
		content string
		modules []Module
		is      error
		want    []string // 错误文本里都要出现
	}{
		{
			name:    "misspelled section",
			content: baseConfig(t) + "databse:\n  default:\n    default: {driver: mysql}\n",
			is:      ErrUnknownSection,
			want:    []string{`"databse"`},
		},
		{
			name:    "misspelled empty section",
			content: baseConfig(t) + "databse: {}\n",
			is:      ErrUnknownSection,
			want:    []string{`"databse"`},
		},
		{
			name:    "empty redis client",
			content: baseConfig(t) + "redis:\n  default: {}\n",
			want:    []string{"redis.default.addrs: required"},
		},
		{
			name:    "section not registered as module",
			content: baseConfig(t) + "article:\n  page_size: 10\n",
			is:      ErrUnknownSection,
			want:    []string{`"article"`},
		},
		{
			name:    "missing app section",
			content: "http:\n  addr: \":8080\"\n",
			want:    []string{"app: section is required"},
		},
		{
			name: "all errors at once",
			content: `
app: {env: staging}
http: {addr: "", shutdown_timeout: 0s, read_timeout: -1s}
log: {level: loud}
lang: {default_language: fr, languages: [en]}
tenant: {resolvers: [cookie]}
redis: {default: {addrs: []}}
cache: {bins: {default: {driver: nope}}}
typo: {a: 1}
`,
			want: []string{
				`"typo"`,
				"app.name: required",
				`app.env: invalid env "staging"`,
				"http.addr: required",
				"http.read_timeout: must not be negative",
				"http.shutdown_timeout: must be positive",
				`log.level: mlog: invalid level "loud"`,
				`lang.default_language: mlang: "fr" is not in languages`,
				`tenant.resolvers[0]: mtenant: unknown resolver "cookie"`,
				"redis.default.addrs: required",
				"cache.bins.default.driver",
			},
		},
		{
			name:    "strict decoding keeps checking other sections",
			content: "app: {name: x}\nhttp: {adr: \":80\"}\nlog: {level: loud}\n",
			want:    []string{"http: mconfig: has invalid keys: adr", "mlog: invalid level"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg, env := writeConfig(t, tt.content)
			_, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, Modules: tt.modules, LookupEnv: noEnv})
			require.Error(t, err)
			if tt.is != nil {
				assert.ErrorIs(t, err, tt.is)
			}
			for _, w := range tt.want {
				assert.Contains(t, err.Error(), w)
			}
		})
	}
}

func TestLoadSettingsDefaults(t *testing.T) {
	cfg, env := writeConfig(t, "app: {name: shop}\nhello: {greeting: hi}\n")
	src, s, err := loadConfig(Options{ConfigFile: cfg, EnvFile: env, Modules: []Module{{Name: "hello"}}, LookupEnv: noEnv})
	require.NoError(t, err)

	assert.Equal(t, appConfig{Name: "shop", Env: EnvProd}, s.app)
	assert.Equal(t, defaultHTTPConfig(), s.http)
	assert.Equal(t, "console", s.log.Outputs[0].Driver, "log falls back to console")
	assert.Nil(t, s.tenant)
	assert.Nil(t, s.cache)
	assert.Empty(t, s.database)
	assert.Empty(t, s.redis)

	// 模块段由模块自己解码
	var hello struct {
		Greeting string `mapstructure:"greeting"`
	}
	require.NoError(t, src.Decode("hello", &hello))
	assert.Equal(t, "hi", hello.Greeting)
}

func TestLoadSettingsEnv(t *testing.T) {
	cfg, env := writeConfig(t, "app: {name: \"${APP_NAME}\", env: \"${APP_ENV:-dev}\"}\nhttp: {request_timeout: \"${TIMEOUT}\"}\n")
	lookup := func(name string) (string, bool) {
		v, ok := map[string]string{"APP_NAME": "shop", "TIMEOUT": "3s"}[name]
		return v, ok
	}
	_, s, err := loadConfig(Options{ConfigFile: cfg, EnvFile: env, LookupEnv: lookup})
	require.NoError(t, err)
	assert.Equal(t, appConfig{Name: "shop", Env: EnvDev}, s.app)
	assert.Equal(t, 3*time.Second, s.http.RequestTimeout)

	_, _, err = loadConfig(Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv})
	assert.ErrorIs(t, err, mconfig.ErrMissingEnv)
}

func TestValidateModules(t *testing.T) {
	tests := []struct {
		name    string
		modules []Module
		want    string // 为空表示合法
	}{
		{name: "valid", modules: []Module{{Name: "article"}, {Name: "user_profile2"}}},
		{name: "no modules"},
		{name: "empty name", modules: []Module{{}}, want: `name ""`},
		{name: "upper case", modules: []Module{{Name: "Article"}}, want: `name "Article"`},
		{name: "starts with digit", modules: []Module{{Name: "1st"}}, want: `name "1st"`},
		{name: "hyphen", modules: []Module{{Name: "my-module"}}, want: `name "my-module"`},
		{name: "too long", modules: []Module{{Name: "a" + strings.Repeat("b", maxModuleName)}}, want: "at most 64"},
		{name: "core section", modules: []Module{{Name: "cache"}}, want: "core config section"},
		{name: "duplicate", modules: []Module{{Name: "article"}, {Name: "user"}, {Name: "article"}},
			want: `modules[2] duplicate module name "article", first registered at modules[0]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateModules(tt.modules)
			if tt.want == "" {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrInvalidModule)
			assert.Contains(t, err.Error(), tt.want)
		})
	}
}

func TestValidateModulesRequires(t *testing.T) {
	tests := []struct {
		name    string
		modules []Module
		want    []string // 为空表示合法；每条都要出现在错误里
	}{
		{name: "registered before", modules: []Module{{Name: "order"}, {Name: "order_item", Requires: []string{"order"}}}},
		{name: "chain", modules: []Module{{Name: "user"}, {Name: "order", Requires: []string{"user"}}, {Name: "order_item", Requires: []string{"order", "user"}}}},
		{
			name:    "not registered",
			modules: []Module{{Name: "order_item", Requires: []string{"order"}}},
			want:    []string{"module order_item requires order, which is not registered; register order before order_item"},
		},
		{
			name:    "registered after",
			modules: []Module{{Name: "order_item", Requires: []string{"order"}}, {Name: "order"}},
			want:    []string{"module order_item requires order, which is registered after it; register order before order_item"},
		},
		{
			name:    "cycle",
			modules: []Module{{Name: "a", Requires: []string{"b"}}, {Name: "b", Requires: []string{"a"}}},
			want:    []string{"module a requires b, which is registered after it"},
		},
		{name: "itself", modules: []Module{{Name: "order", Requires: []string{"order"}}}, want: []string{"module order requires itself"}},
		{
			name:    "all errors at once",
			modules: []Module{{Name: "a", Requires: []string{"x", "b"}}, {Name: "b"}},
			want:    []string{"module a requires x, which is not registered", "module a requires b, which is registered after it"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := validateModules(tt.modules)
			if len(tt.want) == 0 {
				assert.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, ErrUnmetRequirement)
			assert.NotErrorIs(t, err, ErrInvalidModule)
			for _, w := range tt.want {
				assert.Contains(t, err.Error(), w)
			}
		})
	}

	t.Run("together with invalid names", func(t *testing.T) {
		err := validateModules([]Module{{Name: "Bad"}, {Name: "order_item", Requires: []string{"order"}}})
		assert.ErrorIs(t, err, ErrInvalidModule)
		assert.ErrorIs(t, err, ErrUnmetRequirement)
	})
}

func TestNewInvalidModule(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t))
	_, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, Modules: []Module{{Name: "Bad"}}, LookupEnv: noEnv})
	assert.ErrorIs(t, err, ErrInvalidModule)

	_, err = New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, Modules: []Module{{Name: "order_item", Requires: []string{"order"}}}, LookupEnv: noEnv})
	assert.ErrorIs(t, err, ErrUnmetRequirement)
}

func TestNewComponents(t *testing.T) {
	t.Run("only core components", func(t *testing.T) {
		a := newTestApp(t, "")
		assert.Equal(t, "testapp", a.Name)
		assert.Equal(t, EnvTest, a.Env)
		assert.NotNil(t, a.Log)
		assert.NotNil(t, a.Lang)
		assert.Nil(t, a.DB)
		assert.Nil(t, a.Redis)
		assert.Nil(t, a.Cache)
	})

	t.Run("memory cache without redis", func(t *testing.T) {
		a := newTestApp(t, "cache:\n  prefix: t\n  bins:\n    local: {driver: memory}\n")
		require.NotNil(t, a.Cache)
		c := a.Cache.MustBin("local")
		require.NoError(t, c.Set(t.Context(), "k", []byte("v"), 0))
		got, err := c.Get(t.Context(), "k")
		require.NoError(t, err)
		assert.Equal(t, "v", string(got))
	})

	t.Run("database", func(t *testing.T) {
		a := newTestApp(t, sqliteDatabase(t))
		require.NotNil(t, a.DB)
		assert.NoError(t, a.DB.Ping(t.Context()))
	})

	t.Run("redis cache with redis section", func(t *testing.T) {
		// 创建客户端不连接 redis，地址不可达也能创建
		a := newTestApp(t, unreachableRedis(t)+"cache:\n  bins:\n    default: {driver: redis, connection: default}\n")
		require.NotNil(t, a.Redis)
		require.NotNil(t, a.Cache)
		_, err := a.Cache.Bin("default")
		assert.NoError(t, err, "the redis bin gets the redis client")
	})

	t.Run("redis cache without redis section", func(t *testing.T) {
		cfg, env := writeConfig(t, baseConfig(t)+"cache:\n  bins:\n    default: {driver: redis, connection: default}\n")
		_, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "redis is not configured")
	})

	t.Run("missing config file", func(t *testing.T) {
		_, err := New(t.Context(), Options{ConfigFile: "testdata/missing.yaml", LookupEnv: noEnv})
		assert.ErrorIs(t, err, mconfig.ErrNotFound)
	})
}

func TestHTTPConfigValidate(t *testing.T) {
	assert.NoError(t, defaultHTTPConfig().Validate())

	c := defaultHTTPConfig()
	c.Addr, c.IdleTimeout, c.ShutdownTimeout = "", -time.Second, 0
	err := c.Validate()
	require.Error(t, err)
	assert.Len(t, strings.Split(err.Error(), "\n"), 3, "all errors are joined")
}
