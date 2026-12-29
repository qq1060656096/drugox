package mconfig

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	testConfig = "testdata/config.yaml"
	testEnv    = "testdata/app.env"
)

// noEnv 模拟一个空的进程环境。
func noEnv(string) (string, bool) { return "", false }

func TestLoad(t *testing.T) {
	tests := []struct {
		name  string
		file  string
		opts  []Option
		check func(t *testing.T, s *Source)
	}{
		{
			name: "env file",
			file: testConfig,
			opts: []Option{WithEnvFile(testEnv), WithLookupEnv(noEnv)},
			check: func(t *testing.T, s *Source) {
				v := s.Viper()
				assert.Equal(t, "from-env-file", v.GetString("app.secret"))
				// 值里的 # 和 ": " 不破坏结构，同一段里的其他 key 还在
				assert.Equal(t, "root:p#ss: word@tcp(127.0.0.1:3306)/shop", v.GetString("database.default.default.dsn"))
				assert.Equal(t, 100, v.GetInt("database.default.default.max_open_conns"))
				assert.Equal(t, "mysql", v.GetString("database.default.default.driver"))
				// 默认值
				assert.Equal(t, "root@tcp(127.0.0.1:3306)/shop", v.GetString("database.default.replica.dsn"))
				// 字符串切片里的变量也展开
				assert.Equal(t, []string{"api.local", "example.com"}, v.GetStringSlice("http.hosts"))
				// $$ 变成 $，其他 $ 原样保留
				assert.Equal(t, "pa$word$abc", v.GetString("http.password"))
			},
		},
		{
			name: "process env overrides env file",
			file: testConfig,
			opts: []Option{WithEnvFile(testEnv), WithLookupEnv(mapLookup(map[string]string{
				"APP_SECRET":     "from-process",
				"DB_REPLICA_DSN": "replica#1: dsn",
			}))},
			check: func(t *testing.T, s *Source) {
				v := s.Viper()
				assert.Equal(t, "from-process", v.GetString("app.secret"))
				assert.Equal(t, "replica#1: dsn", v.GetString("database.default.replica.dsn"))
				assert.Equal(t, "api.local", v.GetStringSlice("http.hosts")[0])
			},
		},
		{
			name: "process env only",
			file: testConfig,
			opts: []Option{WithEnvFile("testdata/not-exist.env"), WithLookupEnv(mapLookup(map[string]string{
				"APP_SECRET":     "s",
				"DB_DEFAULT_DSN": "dsn",
				"HTTP_HOST":      "h",
			}))},
			check: func(t *testing.T, s *Source) {
				assert.Equal(t, "dsn", s.Viper().GetString("database.default.default.dsn"))
			},
		},
		{
			name: "keys and has",
			file: testConfig,
			opts: []Option{WithEnvFile(testEnv), WithLookupEnv(noEnv)},
			check: func(t *testing.T, s *Source) {
				assert.Equal(t, []string{"app", "database", "http"}, s.Keys())
				assert.True(t, s.Has("database"))
				assert.True(t, s.Has("database.default.default"))
				assert.True(t, s.Has("HTTP.Shutdown_Timeout"))
				assert.False(t, s.Has("cache"))
				assert.False(t, s.Has("database.private"))
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Load(tt.file, tt.opts...)
			require.NoError(t, err)
			tt.check(t, s)
		})
	}
}

func TestLoadDefaultLookupEnv(t *testing.T) {
	t.Setenv("APP_SECRET", "from-os")
	t.Setenv("DB_DEFAULT_DSN", "dsn")
	t.Setenv("HTTP_HOST", "h")

	s, err := Load(testConfig, WithEnvFile(testEnv))
	require.NoError(t, err)
	assert.Equal(t, "from-os", s.Viper().GetString("app.secret"))
}

func TestLoadError(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		opts    []Option
		wantIs  error
		wantErr string
	}{
		{
			name:    "config file not found",
			file:    "testdata/not-exist.yaml",
			wantIs:  ErrNotFound,
			wantErr: "mconfig: file not found: testdata/not-exist.yaml",
		},
		{
			name:    "missing env reported at once",
			file:    "testdata/missing.yaml",
			opts:    []Option{WithLookupEnv(noEnv)},
			wantIs:  ErrMissingEnv,
			wantErr: "mconfig: missing environment variables: MISSING_A, MISSING_B, MISSING_C",
		},
		{
			name:    "missing env without env file",
			file:    testConfig,
			opts:    []Option{WithLookupEnv(noEnv)},
			wantIs:  ErrMissingEnv,
			wantErr: "mconfig: missing environment variables: APP_SECRET, DB_DEFAULT_DSN, HTTP_HOST",
		},
		{
			name:    "bad env file",
			file:    testConfig,
			opts:    []Option{WithEnvFile("testdata/bad.env")},
			wantErr: `mconfig: parse env file testdata/bad.env: line 2: missing "="`,
		},
		{
			name:    "invalid yaml",
			file:    "testdata/invalid.yaml",
			opts:    []Option{WithLookupEnv(noEnv)},
			wantErr: "mconfig: parse testdata/invalid.yaml: ",
		},
		{
			name:    "config file is a directory",
			file:    "testdata",
			opts:    []Option{WithLookupEnv(noEnv)},
			wantErr: "mconfig: read testdata: ",
		},
		{
			name:    "env file cannot be opened",
			file:    testConfig,
			opts:    []Option{WithEnvFile("testdata/bad.env/.env")},
			wantErr: "mconfig: open testdata/bad.env/.env: ",
		},
		{
			name:    "env file is a directory",
			file:    testConfig,
			opts:    []Option{WithEnvFile("testdata")},
			wantErr: "mconfig: parse env file testdata: read testdata: ",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, err := Load(tt.file, tt.opts...)
			require.Error(t, err)
			assert.Nil(t, s)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}

// dbConn 模拟组件的数据库连接配置。
type dbConn struct {
	Driver          string `mapstructure:"driver"`
	DSN             string `mapstructure:"dsn"`
	MaxOpenConns    int    `mapstructure:"max_open_conns"`
	ConnMaxLifetime int    `mapstructure:"conn_max_lifetime"`
}

// httpConfig 模拟组件的 HTTP 配置。
type httpConfig struct {
	ShutdownTimeout time.Duration `mapstructure:"shutdown_timeout"`
	Hosts           []string      `mapstructure:"hosts"`
	Password        string        `mapstructure:"password"`
}

// appConfig 模拟应用的配置。
type appConfig struct {
	Name   string `mapstructure:"name"`
	Secret string `mapstructure:"secret"`
}

// fileConfig 对应整个测试配置文件。
type fileConfig struct {
	App      appConfig                    `mapstructure:"app"`
	Database map[string]map[string]dbConn `mapstructure:"database"`
	HTTP     httpConfig                   `mapstructure:"http"`
}

func TestDecode(t *testing.T) {
	s, err := Load(testConfig, WithEnvFile(testEnv), WithLookupEnv(noEnv))
	require.NoError(t, err)

	wantDatabase := map[string]map[string]dbConn{
		"default": {
			"default": {Driver: "mysql", DSN: "root:p#ss: word@tcp(127.0.0.1:3306)/shop", MaxOpenConns: 100, ConnMaxLifetime: 3600},
			// max_open_conns 是展开后的字符串 "10"，也能解成 int
			"replica": {Driver: "mysql", DSN: "root@tcp(127.0.0.1:3306)/shop", MaxOpenConns: 10, ConnMaxLifetime: 60},
		},
	}
	wantHTTP := httpConfig{ShutdownTimeout: 30 * time.Second, Hosts: []string{"api.local", "example.com"}, Password: "pa$word$abc"}

	tests := []struct {
		name string
		key  string
		out  any
		want any
	}{
		{
			name: "nested map of struct",
			key:  "database",
			out:  &map[string]map[string]dbConn{},
			want: &wantDatabase,
		},
		{
			name: "single struct with int",
			key:  "database.default.default",
			out:  &dbConn{},
			want: &dbConn{Driver: "mysql", DSN: "root:p#ss: word@tcp(127.0.0.1:3306)/shop", MaxOpenConns: 100, ConnMaxLifetime: 3600},
		},
		{
			name: "duration string",
			key:  "http",
			out:  &httpConfig{},
			want: &wantHTTP,
		},
		{
			name: "whole file",
			key:  "",
			out:  &fileConfig{},
			want: &fileConfig{App: appConfig{Name: "myshop", Secret: "from-env-file"}, Database: wantDatabase, HTTP: wantHTTP},
		},
		{
			name: "missing key keeps defaults",
			key:  "cache",
			out:  &httpConfig{ShutdownTimeout: 5 * time.Second},
			want: &httpConfig{ShutdownTimeout: 5 * time.Second},
		},
		{
			name: "defaults kept for absent fields",
			key:  "app",
			out: &struct {
				Name    string `mapstructure:"name"`
				Secret  string `mapstructure:"secret"`
				Version string `mapstructure:"version"`
			}{Version: "v1"},
			want: &struct {
				Name    string `mapstructure:"name"`
				Secret  string `mapstructure:"secret"`
				Version string `mapstructure:"version"`
			}{Name: "myshop", Secret: "from-env-file", Version: "v1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NoError(t, s.Decode(tt.key, tt.out))
			assert.Equal(t, tt.want, tt.out)
		})
	}
}

func TestDecodeError(t *testing.T) {
	typo, err := Load("testdata/typo.yaml", WithLookupEnv(noEnv))
	require.NoError(t, err)
	full, err := Load(testConfig, WithEnvFile(testEnv), WithLookupEnv(noEnv))
	require.NoError(t, err)

	tests := []struct {
		name    string
		src     *Source
		key     string
		out     any
		wantErr []string
	}{
		{
			name:    "misspelled field",
			src:     typo,
			key:     "database",
			out:     &map[string]map[string]dbConn{},
			wantErr: []string{"database.default.default: mconfig: has invalid keys: max_open_con"},
		},
		{
			name:    "unknown top level key",
			src:     full,
			key:     "",
			out:     &struct{ App appConfig }{},
			wantErr: []string{"mconfig: decode: has invalid keys: ", "database", "http"},
		},
		{
			name: "invalid duration",
			src:  full,
			key:  "app",
			out: &struct {
				Name   time.Duration
				Secret string
			}{},
			wantErr: []string{"app.Name: mconfig: ", "invalid duration"},
		},
		{
			name: "duration without a unit",
			src:  full,
			key:  "database.default.default",
			out: &struct {
				Driver, DSN     string
				MaxOpenConns    int           `mapstructure:"max_open_conns"`
				ConnMaxLifetime time.Duration `mapstructure:"conn_max_lifetime"`
			}{},
			wantErr: []string{"database.default.default.conn_max_lifetime: mconfig: duration 3600 has no unit, write it with one, such as 30s or 24h"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.src.Decode(tt.key, tt.out)
			require.Error(t, err)
			for _, want := range tt.wantErr {
				assert.ErrorContains(t, err, want)
			}
		})
	}
}

// TestDecodeErrorPaths 检查每个出错的地方一行，以完整的配置路径开头：映射的 key 用 . 连接，列表下标留在方括号里。
func TestDecodeErrorPaths(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	content := "routing:\n  regions:\n    east:\n      hosts: [{bad: true}]\n      port: many\n"
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := Load(file, WithLookupEnv(noEnv))
	require.NoError(t, err)

	type route struct {
		Hosts []string `mapstructure:"hosts"`
		Port  int      `mapstructure:"port"`
	}
	err = src.Decode("routing", &map[string]map[string]route{})
	require.Error(t, err)
	assert.Equal(t, []string{
		"routing.regions.east.hosts[0]: mconfig: expected type 'string', got unconvertible type 'map[string]interface {}'",
		`routing.regions.east.port: mconfig: cannot parse value as 'int': strconv.ParseInt: invalid syntax`,
	}, strings.Split(err.Error(), "\n"))
}

func TestConfigPath(t *testing.T) {
	for _, tt := range []struct{ key, name, want string }{
		{"routing", "[regions][east].hosts[0]", "routing.regions.east.hosts[0]"},
		{"http", "", "http"},
		{"log", "outputs[1].driver", "log.outputs[1].driver"},
		{"", "App.Name", "App.Name"},
		{"", "", ""},
		{"queue", "[0]", "queue[0]"},
	} {
		assert.Equal(t, tt.want, configPath(tt.key, tt.name), "%q %q", tt.key, tt.name)
	}
}

func TestLoadEmptySections(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	content := "app:\n  name: demo\ntypo: {}\nRedis:\n  Default: {}\nlog:\n"
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))

	s, err := Load(file, WithLookupEnv(noEnv))
	require.NoError(t, err)
	assert.Equal(t, []string{"app", "log", "redis", "typo"}, s.Keys(), "empty sections are kept")
	assert.True(t, s.Has("typo"))
	assert.True(t, s.Has("redis.default"))

	var redis map[string]struct{ Addrs []string }
	require.NoError(t, s.Decode("redis", &redis))
	assert.Contains(t, redis, "default", "an empty client is decoded, so its validation reports the missing fields")

	all := s.AllSettings()
	assert.Equal(t, map[string]any{
		"app":   map[string]any{"name": "demo"},
		"typo":  map[string]any{},
		"redis": map[string]any{"default": map[string]any{}},
		"log":   nil,
	}, all, "AllSettings keeps empty sections")
	all["app"].(map[string]any)["name"] = "changed"
	assert.Equal(t, "demo", s.AllSettings()["app"].(map[string]any)["name"], "AllSettings returns a copy")
}

func TestLoadEmptyFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, nil, 0o600))

	s, err := Load(file, WithLookupEnv(noEnv))
	require.NoError(t, err)
	assert.Empty(t, s.Keys())
}
