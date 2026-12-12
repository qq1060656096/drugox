package mredis_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mredis"
)

func TestConfigValidate(t *testing.T) {
	tests := []struct {
		name     string
		cfg      mredis.Config
		wantErrs []string // 期望的错误，按顺序逐行比较；为空表示没有错误
	}{
		{name: "empty config", cfg: mredis.Config{}},
		{
			name: "valid config",
			cfg: mredis.Config{
				"default":  {Addrs: []string{"127.0.0.1:6379"}, DialTimeout: 5 * time.Second, ReadTimeout: 3 * time.Second, WriteTimeout: 3 * time.Second},
				"cluster":  {Addrs: []string{"10.0.0.1:6379", "10.0.0.2:6379"}, PoolSize: 20, MinIdleConns: 2},
				"sentinel": {Addrs: []string{"10.0.0.1:26379"}, MasterName: "mymaster", DB: 1},
			},
		},
		{
			name:     "no address",
			cfg:      mredis.Config{"default": {}},
			wantErrs: []string{"redis.default.addrs: required"},
		},
		{
			name:     "empty address string",
			cfg:      mredis.Config{"default": {Addrs: []string{"127.0.0.1:6379", ""}}},
			wantErrs: []string{"redis.default.addrs[1]: must not be empty"},
		},
		{
			name: "negative numbers and durations",
			cfg: mredis.Config{"default": {
				Addrs: []string{"127.0.0.1:6379"},
				DB:    -1, PoolSize: -1, MinIdleConns: -1,
				DialTimeout: -time.Second, ReadTimeout: -time.Second, WriteTimeout: -time.Second,
			}},
			wantErrs: []string{
				"redis.default.db: must not be negative",
				"redis.default.pool_size: must not be negative",
				"redis.default.min_idle_conns: must not be negative",
				"redis.default.dial_timeout: must not be negative",
				"redis.default.read_timeout: must not be negative",
				"redis.default.write_timeout: must not be negative",
			},
		},
		{
			name: "all errors returned at once, sorted by client name",
			cfg: mredis.Config{
				"b": {Addrs: []string{"127.0.0.1:6379"}, ReadTimeout: -1},
				"a": {},
			},
			wantErrs: []string{"redis.a.addrs: required", "redis.b.read_timeout: must not be negative"},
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
		})
	}
}
