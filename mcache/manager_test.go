package mcache_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name     string
		cfg      mcache.Config
		wantIs   error    // 期望 errors.Is 能匹配的哨兵错误
		wantErrs []string // 期望的错误，按顺序逐行比较；为空表示没有错误
	}{
		{name: "empty config", cfg: mcache.Config{}},
		{
			name: "valid config",
			cfg: mcache.Config{Prefix: "myshop", Bins: map[string]mcache.BinConfig{
				"default":    {Driver: "memory", TTL: time.Hour},
				"global_bin": {Driver: "memory", Scope: mcache.ScopeGlobal},
				"tenant_2":   {Driver: "memory", Scope: mcache.ScopeTenant, Options: map[string]any{"max_entries": 10}},
			}},
		},
		{
			name:     "invalid bin name",
			cfg:      mcache.Config{Bins: map[string]mcache.BinConfig{"Bad-Bin": {Driver: "memory"}}},
			wantErrs: []string{"cache.bins.Bad-Bin: invalid bin name, only a-z, 0-9 and _ are allowed"},
		},
		{
			name:     "driver is required",
			cfg:      mcache.Config{Bins: map[string]mcache.BinConfig{"default": {}}},
			wantErrs: []string{"cache.bins.default.driver: required"},
		},
		{
			name:     "driver not registered",
			cfg:      mcache.Config{Bins: map[string]mcache.BinConfig{"default": {Driver: "memcached"}}},
			wantIs:   mcache.ErrUnknownDriver,
			wantErrs: []string{`cache.bins.default.driver: mcache: unknown driver "memcached"`},
		},
		{
			name:     "invalid scope",
			cfg:      mcache.Config{Bins: map[string]mcache.BinConfig{"default": {Driver: "memory", Scope: "user"}}},
			wantErrs: []string{`cache.bins.default.scope: invalid scope "user", must be global or tenant`},
		},
		{
			name:     "negative ttl",
			cfg:      mcache.Config{Bins: map[string]mcache.BinConfig{"default": {Driver: "memory", TTL: -time.Second}}},
			wantErrs: []string{"cache.bins.default.ttl: must not be negative"},
		},
		{
			name: "all errors are returned at once, sorted by bin name",
			cfg: mcache.Config{Bins: map[string]mcache.BinConfig{
				"b":  {Driver: "memory", Scope: "x", TTL: -1},
				"a":  {},
				"C1": {Driver: "memory"},
			}},
			wantErrs: []string{
				"cache.bins.C1: invalid bin name, only a-z, 0-9 and _ are allowed",
				"cache.bins.a.driver: required",
				`cache.bins.b.scope: invalid scope "x", must be global or tenant`,
				"cache.bins.b.ttl: must not be negative",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.cfg.Validate()
			if len(tt.wantErrs) == 0 {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Equal(t, tt.wantErrs, strings.Split(err.Error(), "\n"))
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
		})
	}
}

func TestNewError(t *testing.T) {
	tests := []struct {
		name    string
		bins    map[string]mcache.BinConfig
		wantIs  error
		wantErr string
	}{
		{
			name:    "invalid config",
			bins:    map[string]mcache.BinConfig{"default": {Driver: "memcached"}},
			wantIs:  mcache.ErrUnknownDriver,
			wantErr: `cache.bins.default.driver: mcache: unknown driver "memcached"`,
		},
		{
			name:    "unknown driver option",
			bins:    map[string]mcache.BinConfig{"local": {Driver: "memory", Options: map[string]any{"max_entry": 10}}},
			wantErr: "mcache: open bin local: decode options: ",
		},
		{
			name:    "invalid driver option",
			bins:    map[string]mcache.BinConfig{"local": {Driver: "memory", Options: map[string]any{"max_entries": -1}}},
			wantErr: "mcache: open bin local: max_entries must not be negative",
		},
		{
			name:    "driver creation failed",
			bins:    map[string]mcache.BinConfig{"b": {Driver: spyDriver, Options: map[string]any{"fail_open": true}}},
			wantErr: "mcache: open bin b: open failed",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := mcache.New(mcache.Config{Bins: tt.bins}, mcache.Env{})
			assert.Nil(t, m)
			require.ErrorContains(t, err, tt.wantErr)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
		})
	}
}

// TestNewClosesOnFailure 验证某个 bin 创建失败时，已经创建的 Store 会被关闭。
func TestNewClosesOnFailure(t *testing.T) {
	id := t.Name() + "/a"
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
		"a": {Driver: spyDriver, Options: map[string]any{"id": id}}, // 按 bin 名排序，a 先创建
		"b": {Driver: spyDriver, Options: map[string]any{"fail_open": true}},
	}}, mcache.Env{})
	require.EqualError(t, err, "mcache: open bin b: open failed")
	assert.Nil(t, m)
	_, closed := spyClosed.Load(id)
	assert.True(t, closed, "a's Store should have been closed")
}

func TestManagerBin(t *testing.T) {
	m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{
		"default": {Driver: "memory"},
		"local":   {Driver: "memory"},
	}})

	c, err := m.Bin("default")
	require.NoError(t, err)
	assert.Same(t, c, m.MustBin("default"), "the same name should return the same instance")
	assert.NotSame(t, c, m.MustBin("local"))

	_, err = m.Bin("nope")
	require.ErrorIs(t, err, mcache.ErrBinNotFound)
	assert.EqualError(t, err, "mcache: bin not found: nope")
	assert.PanicsWithError(t, "mcache: bin not found: nope", func() { m.MustBin("nope") })
}

func TestManagerClose(t *testing.T) {
	ids := []string{t.Name() + "/a", t.Name() + "/b", t.Name() + "/c"}
	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
		"a": {Driver: spyDriver, Options: map[string]any{"id": ids[0], "fail_close": true}},
		"b": {Driver: spyDriver, Options: map[string]any{"id": ids[1]}},
		"c": {Driver: spyDriver, Options: map[string]any{"id": ids[2], "fail_close": true}},
	}}, mcache.Env{})
	require.NoError(t, err)

	want := "mcache: close bin c: close failed\nmcache: close bin a: close failed"
	require.EqualError(t, m.Close(), want, "closes in reverse creation order and aggregates all errors")
	for _, id := range ids {
		_, closed := spyClosed.Load(id)
		assert.True(t, closed, "%s should have been closed", id)
	}
	assert.EqualError(t, m.Close(), want, "repeated Close returns the first result")
}
