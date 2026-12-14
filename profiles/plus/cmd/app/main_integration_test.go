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
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/article/service"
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
	cfg.DBName = "drugox_plus_test_" + strings.ToLower(rand.Text()[:8])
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

// testApp 是用项目的配置文件和 .env.example 启动的应用，数据库、Redis、Kafka 换成测试用的。
type testApp struct {
	*app.App
	srv *httptest.Server
}

// startApp 建测试库、启动进程内的 Kafka（kfake），像 docker compose 的 migrate 服务一样执行 migrate up 建表、
// queue topic create 建 topic、queue consumer create 建消费组，再创建、Boot 应用，在 httptest 服务器上提供 HTTP 接口。
// 没有设置环境变量时跳过测试。
func startApp(t *testing.T) *testApp {
	t.Helper()
	redisAddr := os.Getenv("DRUGOX_TEST_REDIS_ADDR")
	if redisAddr == "" {
		t.Skip("DRUGOX_TEST_REDIS_ADDR is not set")
	}
	dsn := createDatabase(t)
	kafka, err := kfake.NewCluster(kfake.NumBrokers(1))
	require.NoError(t, err, "start kfake")
	t.Cleanup(kafka.Close)
	env := map[string]string{
		"DB_DEFAULT_DSN": dsn,
		"REDIS_ADDR":     redisAddr,
		// 随机的缓存前缀，不和别的测试、别的应用共用 key
		"CACHE_PREFIX":            "drugox-plus-test-" + strings.ToLower(rand.Text()[:8]),
		"KAFKA_BOOTSTRAP_SERVERS": strings.Join(kafka.ListenAddrs(), ","), // kfake 上没有 topic，和开发环境一样由 queue topic create 建
	}
	configFile, err := filepath.Abs("../../config/config.yaml")
	require.NoError(t, err)
	envFile, err := filepath.Abs("../../.env.example")
	require.NoError(t, err)
	// 测试时换到临时目录，避免启用文件日志后在源码目录里留下文件
	t.Chdir(t.TempDir())

	// 和 docker compose 的 migrate 服务一样按部署顺序执行 migrate up、queue topic create、queue consumer create。
	// 命令从进程环境变量和 .env 文件取变量，用 t.Setenv 把上面的变量传给它，测试结束后恢复
	for k, v := range env {
		t.Setenv(k, v)
	}
	for _, args := range [][]string{{"migrate", "up"}, {"queue", "topic", "create", "--all"}, {"queue", "consumer", "create", "--all"}} {
		cmd := app.Command(options()) // 和 main.go 注册的模块、迁移一致
		cmd.SetArgs(append(args, "--config", configFile, "--env-file", envFile))
		cmd.SetOut(io.Discard)
		require.NoError(t, cmd.ExecuteContext(t.Context()), strings.Join(args, " "))
	}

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
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return &testApp{App: a, srv: srv}
}

// do 发送请求，返回状态码和响应体；body 不为空时作为 JSON 请求体。
func (ta *testApp) do(t *testing.T, method, path, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, ta.srv.URL+path, strings.NewReader(body))
	require.NoError(t, err)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := ta.srv.Client().Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(b)
}

// TestApp 启动应用，走一遍文章的增删改查，检查就绪检查和缓存。
func TestApp(t *testing.T) {
	a := startApp(t)
	do := func(method, path, body string) (int, string) {
		t.Helper()
		return a.do(t, method, path, body)
	}
	bin := a.Cache.MustBin("default")
	t.Cleanup(func() { // 先于 Shutdown 执行：删除本测试写进 Redis 的 key
		assert.NoError(t, bin.DeleteAll(context.Background()))
	})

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

// TestQueue 启动应用，运行所有消费组，检查两个示例：webhook（events 连接，Kafka）收到的两条一条处理成功、
// 不是 JSON 的进死信；mail（main 连接，MySQL）提交的邮件发送成功，解不出来的消息进死信。
func TestQueue(t *testing.T) {
	a := startApp(t)

	for _, body := range []string{`{"action":"opened"}`, "a=1"} {
		status, resp := a.do(t, http.MethodPost, "/webhooks/github", body)
		require.Equal(t, http.StatusAccepted, status, resp)
	}
	status, resp := a.do(t, http.MethodPost, "/mails", `{"to":"gopher@example.com","subject":"Hello","body":"Hi"}`)
	require.Equal(t, http.StatusAccepted, status, resp)
	// 绕过接口直接往 mail.send 发一条解不出来的消息
	_, err := a.Queue.MustConnection("main").MustProducer("mail").Send(t.Context(), "mail.send",
		mqueue.Message{Key: "gopher@example.com", Value: []byte("not json")})
	require.NoError(t, err)

	tests := []struct {
		connection string
		groupID    string
		key        string
		value      string
		err        string
	}{
		{connection: "events", groupID: "webhook.process", key: "github", value: "a=1", err: "webhook: body is not valid json"},
		{connection: "main", groupID: "mail.deliver", key: "gopher@example.com", value: "not json",
			err: "decode mail: invalid character 'o' in literal null (expecting 'u')"},
	}

	// 和 queue consumer run --all 一样运行所有消费组，等积压处理完、两个消费组的死信里各有一条后停止
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Queue.Run(ctx) }()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		for _, tt := range tests {
			conn := a.Queue.MustConnection(tt.connection)
			lags, err := conn.Lag(t.Context(), tt.groupID)
			require.NoError(c, err)
			pending, err := conn.DeadLetterPending(t.Context(), tt.groupID)
			require.NoError(c, err)
			var lag, dead int64
			for _, l := range lags {
				lag += l.Lag
			}
			for _, p := range pending {
				dead += p.Pending
			}
			assert.Zero(c, lag, "%s: messages still to handle", tt.groupID)
			assert.EqualValues(c, 1, dead, "%s: dead letters", tt.groupID)
		}
	}, 60*time.Second, 200*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	for _, tt := range tests {
		t.Run(tt.groupID, func(t *testing.T) {
			dead, err := a.Queue.MustConnection(tt.connection).DeadLetters(t.Context(), tt.groupID, mqueue.DeadLetterFilter{})
			require.NoError(t, err)
			require.Len(t, dead, 1)
			assert.Equal(t, tt.key, dead[0].Message.Key)
			assert.Equal(t, tt.value, string(dead[0].Message.Value))
			assert.Equal(t, 1, dead[0].Attempts, "a permanent error is not retried")
			assert.Equal(t, tt.err, dead[0].Error)
		})
	}
}
