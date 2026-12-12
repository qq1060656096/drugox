//go:build integration

package main

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mhttpx"

	"github.com/qq1060656096/drugox/profiles/standard/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/standard/internal/module/article/service"
)

// createDatabase 在 DRUGOX_TEST_MYSQL_DSN（不带库名）指向的 MySQL 上建一个随机名字的空库，
// 测试结束时删除，返回连到这个库的 DSN（loc=Local，和 .env.example 一致）。没有设置环境变量时跳过测试。
func createDatabase(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("DRUGOX_TEST_MYSQL_DSN")
	if dsn == "" {
		t.Skip("DRUGOX_TEST_MYSQL_DSN is not set")
	}
	cfg, err := mysql.ParseDSN(dsn)
	require.NoError(t, err)
	cfg.DBName = "drugox_standard_test_" + strings.ToLower(rand.Text()[:8])
	cfg.Loc = time.Local

	db, err := sql.Open("mysql", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	_, err = db.ExecContext(t.Context(), "CREATE DATABASE `"+cfg.DBName+"`")
	require.NoError(t, err)
	t.Cleanup(func() { // 先于上面的 Close 执行
		_, err := db.Exec("DROP DATABASE `" + cfg.DBName + "`")
		assert.NoError(t, err)
	})
	return cfg.FormatDSN()
}

// TestApp 用项目的配置文件和 .env.example 启动应用，数据库、Redis 换成测试用的，
// 先执行 migrate up 建表，再走一遍文章的增删改查，检查就绪检查和缓存。
func TestApp(t *testing.T) {
	redisAddr := os.Getenv("DRUGOX_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("DRUGOX_TEST_REDIS_ADDR is not set")
	}
	env := map[string]string{
		"DB_DEFAULT_DSN": createDatabase(t),
		"REDIS_ADDR":     redisAddr,
		// 随机的缓存前缀，不和别的测试、别的应用共用 key
		"CACHE_PREFIX": "drugox-standard-test-" + strings.ToLower(rand.Text()[:8]),
	}
	configFile, err := filepath.Abs("../../config/config.yaml")
	require.NoError(t, err)
	envFile, err := filepath.Abs("../../.env.example")
	require.NoError(t, err)
	// 文件日志写在当前目录的 runtime/logs/ 下，测试时换到临时目录，不在源码目录里留下文件
	t.Chdir(t.TempDir())

	// 和 docker compose 的 migrate 服务一样执行 migrate up 建表。命令从进程环境变量和 .env 文件取变量，
	// 用 t.Setenv 把上面的变量传给它，测试结束后恢复
	for k, v := range env {
		t.Setenv(k, v)
	}
	migrate := app.Command(options()) // 和 main.go 注册的模块、迁移一致
	migrate.SetArgs([]string{"migrate", "up", "--config", configFile, "--env-file", envFile})
	require.NoError(t, migrate.ExecuteContext(t.Context()))

	opts := options() // 和 main.go 注册的模块一致
	opts.ConfigFile = configFile
	opts.EnvFile = envFile
	// 只用上面的变量和 .env.example，不受本机环境变量影响
	opts.LookupEnv = func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
	a, err := app.New(opts)
	require.NoError(t, err)
	t.Cleanup(func() {
		// t.Context() 在 Cleanup 之前已经取消，这里另建 ctx
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, a.Shutdown(ctx))
	})

	require.NoError(t, a.Boot(t.Context()))
	bin := a.Cache.MustBin("default")
	t.Cleanup(func() { // 先于 Shutdown 执行：删除本测试写进 Redis 的 key
		assert.NoError(t, bin.DeleteAll(context.Background()))
	})
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)

	// do 发送请求，返回状态码和响应体；body 不为空时作为 JSON 请求体
	do := func(method, path, body string) (int, string) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), method, srv.URL+path, strings.NewReader(body))
		require.NoError(t, err)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := srv.Client().Do(req)
		require.NoError(t, err)
		defer resp.Body.Close()
		b, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		return resp.StatusCode, string(b)
	}

	status, body := do(http.MethodGet, "/readyz", "")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, `{"status":"ok","checks":{"database":"ok","redis":"ok"}}`, body)

	// 新建
	status, created := do(http.MethodPost, "/articles", `{"title":"Hello","body":"World"}`)
	require.Equal(t, http.StatusCreated, status, created)
	var out service.Output
	require.NoError(t, json.Unmarshal([]byte(created), &out))
	assert.Equal(t, "Hello", out.Title)
	assert.Equal(t, biz.StatusDraft, out.Status)
	path := "/articles/" + strconv.FormatUint(out.ID, 10)
	key := "article:" + strconv.FormatUint(out.ID, 10)

	// 读：和新建的响应完全一样（时间精确到毫秒），读过之后在缓存里
	status, body = do(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, created, body)
	// 缓存格式由 data 层决定（JSON 字段名同响应体），这里只按 JSON 检查
	cached, err := mcache.GetJSON[map[string]any](t.Context(), bin, key)
	require.NoError(t, err, "article is cached after get")
	assert.Equal(t, "Hello", cached["title"])
	status, body = do(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, created, body, "served from cache")

	// 修改：删除缓存，之后读到的是新内容
	status, updated := do(http.MethodPut, path, `{"title":"Hello v2","body":"World v2","status":"published"}`)
	require.Equal(t, http.StatusOK, status, updated)
	_, err = bin.Get(t.Context(), key)
	require.ErrorIs(t, err, mcache.ErrMiss, "update invalidates the cache")
	status, body = do(http.MethodGet, path, "")
	require.Equal(t, http.StatusOK, status, body)
	assert.JSONEq(t, updated, body)
	require.NoError(t, json.Unmarshal([]byte(body), &out))
	assert.Equal(t, "Hello v2", out.Title)
	assert.Equal(t, biz.StatusPublished, out.Status)

	// 列表
	status, body = do(http.MethodGet, "/articles", "")
	require.Equal(t, http.StatusOK, status, body)
	var list service.ListOutput
	require.NoError(t, json.Unmarshal([]byte(body), &list))
	assert.Equal(t, int64(1), list.Total)
	require.Len(t, list.Items, 1)
	assert.Equal(t, out.ID, list.Items[0].ID)

	// 删除：之后读不到，默认语言是中文
	status, body = do(http.MethodDelete, path, "")
	require.Equal(t, http.StatusNoContent, status, body)
	status, body = do(http.MethodGet, path, "")
	require.Equal(t, http.StatusNotFound, status, body)
	var p mhttpx.Problem
	require.NoError(t, json.Unmarshal([]byte(body), &p))
	assert.Equal(t, "记录不存在", p.Detail)
}
