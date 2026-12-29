//go:build integration

package app

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
)

// integrationConfig 返回带 database（default.default 指向新建的测试库）、redis、cache 段的配置，
// redisAddr 为空时用测试 Redis。cache 前缀是随机的，测试结束时删除写入的 key。
func integrationConfig(t *testing.T, redisAddr string) string {
	t.Helper()
	dsn := testutil.MySQLDSN(t)
	if redisAddr == "" {
		redisAddr = testutil.RedisAddr(t)
	}
	db := testutil.CreateDatabase(t, dsn, "drugox_app")
	return baseConfig(t) + fmt.Sprintf(`
database:
  default:
    default:
      driver: mysql
      dsn: %q
      max_open_conns: 5
redis:
  default:
    addrs: [%q]
cache:
  prefix: drugox_app_test_%s
  bins:
    default: {driver: redis, connection: default}
`, testutil.DSNWithDatabase(t, dsn, db), redisAddr, rand.Text()[:8])
}

func TestIntegrationReady(t *testing.T) {
	cfg, env := writeConfig(t, integrationConfig(t, ""))
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{Name: "items"}}})
	require.NoError(t, err)
	cleanupShutdown(t, a)
	require.NotNil(t, a.DB)
	require.NotNil(t, a.Redis)
	require.NotNil(t, a.Cache)
	require.NoError(t, a.Boot(testContext(t)))

	rec := serve(a.Handler(), http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.JSONEq(t, `{"status":"ok","checks":{"database":"ok","redis":"ok"}}`, rec.Body.String())

	// cache 用的是 mredis 的客户端；先于 Shutdown 删除写入的 key
	ctx := testContext(t)
	c := a.Cache.MustBin("default")
	t.Cleanup(func() { assert.NoError(t, c.DeleteAll(context.Background())) }) // 在 Shutdown 之前执行
	require.NoError(t, c.Set(ctx, "k", []byte("v"), time.Minute))
	got, err := c.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, "v", string(got))
}

func TestIntegrationRedisUnreachable(t *testing.T) {
	// 拿一个空闲端口再关掉，保证没有服务在监听
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := ln.Addr().String()
	require.NoError(t, ln.Close())

	cfg, env := writeConfig(t, integrationConfig(t, addr))
	a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv})
	require.NoError(t, err, "creating clients does not connect to redis")
	cleanupShutdown(t, a)

	rec := serve(a.Handler(), http.MethodGet, "/readyz", nil)
	require.Equal(t, http.StatusServiceUnavailable, rec.Code, rec.Body.String())
	var body struct {
		Status string            `json:"status"`
		Checks map[string]string `json:"checks"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Equal(t, "fail", body.Status)
	assert.Equal(t, "ok", body.Checks["database"])
	assert.NotEqual(t, "ok", body.Checks["redis"])

	err = a.Boot(testContext(t))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "app: ping redis")
}
