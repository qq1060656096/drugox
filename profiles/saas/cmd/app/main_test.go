package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 单元测试用 SQLite 代替 MySQL，不依赖外部服务
	"github.com/qq1060656096/drugox/mqueue"
)

// TestVersionCommand 通过 main 执行 version 子命令：它不读配置、不连数据库，检查命令行能正常装配和执行。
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

// TestQueueConfig 按 config/config.yaml 和 .env.example 创建队列，注册 options() 里各模块的消费组：配置能通过校验，
// 模块用到的连接、消费组都在配置里，配置里的每个消费组也都有模块注册。启动应用时同样会检查，但要连 MySQL；
// 这里队列不连后端，数据库连接用 SQLite 代替，单元测试里就能发现名字对不上。
func TestQueueConfig(t *testing.T) {
	src, err := mconfig.Load("../../config/config.yaml", mconfig.WithEnvFile("../../.env.example"),
		mconfig.WithLookupEnv(func(string) (string, bool) { return "", false })) // 只用 .env.example，不受本机环境变量影响
	require.NoError(t, err)
	var cfg mqueue.Config
	require.NoError(t, src.Decode("queue", &cfg))

	db, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite",
		DSN: filepath.Join(t.TempDir(), "app.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"}}})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, db.Close()) })
	q, err := mqueue.New(cfg, mqueue.Env{DB: db.Conn})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, q.Close()) })

	a := &app.App{Queue: q}
	for _, m := range options().Modules {
		if m.Consumers != nil {
			require.NotPanics(t, func() { m.Consumers(a) }, m.Name)
		}
	}
	require.NoError(t, q.CheckConsumers())
}
