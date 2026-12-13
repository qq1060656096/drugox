package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mqueue"
)

// testOptions 返回和 main.go 一致的模块、迁移，用项目的配置文件和 .env.example，不受本机环境变量影响。
// 配置里队列的库文件 runtime/queue.db 相对当前目录，调用方先换到临时目录，不在源码目录里留下文件。
func testOptions(t *testing.T) app.Options {
	t.Helper()
	configFile, err := filepath.Abs("../../config/config.yaml")
	require.NoError(t, err)
	envFile, err := filepath.Abs("../../.env.example")
	require.NoError(t, err)
	opts := options()
	opts.ConfigFile = configFile
	opts.EnvFile = envFile
	opts.LookupEnv = func(string) (string, bool) { return "", false }
	return opts
}

// TestApp 是冒烟测试：在临时目录里像 make migrate 一样建表、建 topic，用项目的配置启动应用（不监听端口），
// 检查健康检查和示例接口；再运行消费者，等收到的两条 webhook 处理完：JSON 处理成功，不是 JSON 的进死信。
func TestApp(t *testing.T) {
	opts := testOptions(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("runtime", 0o755))

	// 和 make migrate 一样：migrate up 建队列的表，queue topic create 建配置里声明的 topic
	for _, args := range [][]string{{"migrate", "up"}, {"queue", "topic", "create"}} {
		cmd := app.Command(opts)
		cmd.SetArgs(args)
		cmd.SetOut(io.Discard)
		require.NoError(t, cmd.ExecuteContext(t.Context()), strings.Join(args, " "))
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

	tests := []struct {
		name    string
		method  string
		path    string
		body    string
		status  int
		message string // 不为空时检查响应的 message
	}{
		{name: "healthz", method: http.MethodGet, path: "/healthz", status: http.StatusOK},
		{name: "readyz", method: http.MethodGet, path: "/readyz", status: http.StatusOK},
		{name: "hello", method: http.MethodGet, path: "/hello?name=Gopher", status: http.StatusOK, message: "你好，Gopher！"},
		{name: "webhook", method: http.MethodPost, path: "/webhooks/github", body: `{"action":"opened"}`, status: http.StatusAccepted},
		{name: "webhook not json", method: http.MethodPost, path: "/webhooks/github", body: "a=1", status: http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), tt.method, srv.URL+tt.path, strings.NewReader(tt.body))
			require.NoError(t, err)
			resp, err := srv.Client().Do(req)
			require.NoError(t, err)
			defer func() { assert.NoError(t, resp.Body.Close()) }()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			require.Equal(t, tt.status, resp.StatusCode, string(body))
			if tt.message != "" {
				var got struct {
					Message string `json:"message"`
				}
				require.NoError(t, json.Unmarshal(body, &got))
				assert.Equal(t, tt.message, got.Message)
			}
		})
	}

	// 和 queue consumer run 一样运行所有消费者，等积压处理完、死信里有一条后停止
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Queue.Run(ctx) }()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		lag, err := a.Queue.Lag(t.Context(), "webhook_process")
		require.NoError(c, err)
		pending, err := a.Queue.DeadLetterLag(t.Context(), "webhook_process")
		require.NoError(c, err)
		assert.Zero(c, sumLag(lag), "messages still to handle")
		assert.EqualValues(c, 1, sumLag(pending), "dead letters")
	}, 30*time.Second, 100*time.Millisecond)
	cancel()
	require.NoError(t, <-done)

	dead, err := a.Queue.DeadLetters(t.Context(), "webhook_process", mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, "a=1", string(dead[0].Message.Value))
	assert.Equal(t, "github", dead[0].Message.Key)
	assert.Equal(t, "webhook: body is not valid json", dead[0].Error)
}

// sumLag 返回各分区积压的总条数。
func sumLag(lag []mqueue.PartitionLag) int64 {
	var n int64
	for _, l := range lag {
		n += l.Lag
	}
	return n
}

// TestVersionCommand 通过 main 执行 version 子命令：它不读配置，检查命令行能正常装配和执行。
func TestVersionCommand(t *testing.T) {
	args, stdout := os.Args, os.Stdout
	t.Cleanup(func() { os.Args, os.Stdout = args, stdout })
	out, err := os.Create(filepath.Join(t.TempDir(), "stdout"))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, out.Close()) })

	os.Args, os.Stdout = []string{"app", "version"}, out
	main()
	os.Stdout = stdout

	b, err := os.ReadFile(out.Name())
	require.NoError(t, err)
	assert.Contains(t, string(b), "app:    ")
	assert.Contains(t, string(b), "drugox: ")
	assert.Contains(t, string(b), "go:     "+runtime.Version())
}
