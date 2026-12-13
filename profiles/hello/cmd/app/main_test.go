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
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
)

// TestApp 是冒烟测试：用项目的配置文件和 .env.example 启动应用（不监听端口），检查健康检查和示例接口。
func TestApp(t *testing.T) {
	opts := options() // 和 main.go 注册的模块一致
	opts.ConfigFile = "../../config/config.yaml"
	opts.EnvFile = "../../.env.example"
	// 只用 .env.example，不受本机环境变量影响
	opts.LookupEnv = func(string) (string, bool) { return "", false }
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
		name     string
		path     string
		language string // Accept-Language 请求头，为空时不传
		status   int
		message  string // 不为空时检查响应的 message
	}{
		{name: "healthz", path: "/healthz", status: http.StatusOK},
		{name: "hello in chinese", path: "/hello?name=Gopher", language: "zh-CN", status: http.StatusOK, message: "你好，Gopher！"},
		{name: "hello in english", path: "/hello?name=Gopher", language: "en", status: http.StatusOK, message: "Hi, Gopher!"},
		{name: "hello in default language", path: "/hello", status: http.StatusOK, message: "你好，World！"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+tt.path, nil)
			require.NoError(t, err)
			if tt.language != "" {
				req.Header.Set("Accept-Language", tt.language)
			}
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
