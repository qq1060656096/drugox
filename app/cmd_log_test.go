package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mjob"
)

// TestCommandLogStream 检查只有常驻的 serve、queue consumer run 按配置选控制台的输出流，
// 其他命令的日志都写到标准错误：标准输出只有命令自己的输出，可以重定向给脚本解析。
func TestCommandLogStream(t *testing.T) {
	const message = "module booted" // 模块在 Boot 里记的日志
	outputs := map[string]string{
		"stream: stdout": "log:\n  outputs:\n    - {driver: console, stream: stdout}\n",
		"default stream": "log:\n  outputs:\n    - {driver: console, format: json}\n",
		"no outputs":     "log: {level: info}\n",
	}
	tests := []struct {
		name       string
		args       []string
		wantStdout bool
	}{
		{name: "module command", args: []string{"shop", "list"}},
		{name: "job run", args: []string{"job", "run", "shop:clean"}},
		{name: "route list", args: []string{"route", "list"}},
		{name: "serve", args: []string{"serve"}, wantStdout: true},
		{name: "queue consumer run", args: []string{"queue", "consumer", "run", "--all"}, wantStdout: true},
	}
	for output, logConfig := range outputs {
		for _, tt := range tests {
			t.Run(output+"/"+tt.name, func(t *testing.T) {
				cfg, env := writeConfig(t, "app: {name: shop}\nhttp: {addr: \"127.0.0.1:0\"}\n"+logConfig+queueConfig(newStore(t)))
				ctx, cancel := context.WithCancel(testContext(t))
				defer cancel()
				opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{
					Name: "shop",
					Boot: func(ctx context.Context, a *App) error {
						a.Log.Slog().InfoContext(ctx, message)
						if tt.wantStdout {
							cancel() // 常驻的命令启动后就停下
						}
						return nil
					},
					Commands: func(context.Context, *App) []*cobra.Command {
						list := &cobra.Command{Use: "list", Run: func(*cobra.Command, []string) {}}
						parent := &cobra.Command{Use: "shop"}
						parent.AddCommand(list)
						return []*cobra.Command{parent}
					},
					Jobs: func(*App) []mjob.Job {
						return []mjob.Job{{Name: "clean", Run: func(context.Context) error { return nil }}}
					},
					Consumers: func(*App) []Consumer {
						return []Consumer{
							{Connection: "main", GroupID: "order.inventory", Handler: noopHandler},
							{Connection: "main", GroupID: "order.statistics", Handler: noopHandler},
							{Connection: "events", GroupID: "audit", Handler: noopHandler},
						}
					},
				}}}

				stdout, stderr := captureStd(t, func() {
					_, _, _ = executeOptions(t, ctx, opts, tt.args...) // 取消后常驻的命令可能返回错误，这里只看日志
				})
				if tt.wantStdout {
					assert.Contains(t, stdout, message)
					assert.NotContains(t, stderr, message)
				} else {
					assert.Empty(t, stdout)
					assert.Contains(t, stderr, message)
				}
			})
		}
	}
}

// captureStd 执行 fn，返回期间写到进程的标准输出和标准错误的内容。用它的测试不能并行。
func captureStd(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
	dir := t.TempDir()
	open := func(name string) *os.File {
		f, err := os.Create(filepath.Join(dir, name))
		require.NoError(t, err)
		return f
	}
	os.Stdout, os.Stderr = open("stdout"), open("stderr")
	fn()
	read := func(f *os.File) string {
		assert.NoError(t, f.Close())
		b, err := os.ReadFile(f.Name())
		require.NoError(t, err)
		return string(b)
	}
	return read(os.Stdout), read(os.Stderr)
}
