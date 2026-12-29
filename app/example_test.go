package app_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing/fstest"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mjob"
	"github.com/qq1060656096/drugox/mlang"
)

// helloModule 是示例模块。实际项目里每个模块一个目录（internal/module/<名字>），
// 翻译用 //go:embed translations 嵌入，再用 fs.Sub 定位到 translations 目录。
func helloModule() app.Module {
	var greeting string // Boot 里组装的服务，Routes 里使用
	return app.Module{
		Name: "hello", // 也是配置段名和建议的日志通道名
		Translations: fstest.MapFS{
			"zh-CN.toml": {Data: []byte("[\"Hello, {{.Name}}!\"]\nother = \"你好，{{.Name}}！\"\n")},
		},
		Boot: func(ctx context.Context, a *app.App) error {
			// 在这里取 a.DB、a.Cache、a.Log 等组装服务；模块配置用 a.Config.Decode("hello", &cfg)
			greeting = "Hello, {{.Name}}!"
			a.Log.Channel("hello").InfoContext(ctx, "hello module booted")
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			// r 是本模块独立的路由分组，r.Use 只作用于本模块
			r.Get("/hello", mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
				msg := mlang.T(r.Context(), greeting, map[string]any{"Name": "Gopher"})
				return mhttpx.WriteJSON(w, http.StatusOK, map[string]string{"message": msg})
			}))
		},
		Shutdown: func(ctx context.Context) error {
			return nil // 释放 Boot 里申请的资源
		},
		Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
			// 构造命令时 a 还没有初始化，只能在 Run/RunE 里使用；lctx 用来翻译帮助文字
			return []*cobra.Command{{
				Use:   "greet",
				Short: mlang.T(lctx, "Print a greeting"),
				RunE: func(cmd *cobra.Command, args []string) error {
					fmt.Fprintln(cmd.OutOrStdout(), "hello from", a.Name)
					return nil
				},
			}}
		},
		Jobs: func(a *app.App) []mjob.Job {
			// 和 Commands 一样，只能在 Run 里使用 a；由系统定时任务调用 job run hello:ping 执行
			return []mjob.Job{{
				Name:        "ping", // 不用带模块名，完整的任务名是 hello:ping
				Description: "Log a ping",
				Run: func(ctx context.Context) error {
					a.Log.Channel("hello").InfoContext(ctx, "ping")
					return nil
				},
			}}
		},
	}
}

// 项目的 cmd/app/main.go 只调用 Main：模块显式传入，按注册顺序启动；有数据库迁移时用 Migrations 传入迁移目录，
// 通常是项目 migrations 包用 embed 嵌入的 FS。
// 子命令：serve、lang extract、config check、module list、route list、job list、job run、migrate status、
// migrate up、version，以及模块的 Commands。
func ExampleMain() {
	app.Main(app.Options{
		Modules: []app.Module{helloModule()},
		// Migrations: migrations.FS,
	})
}

// 测试里不经过命令行：New → Boot → 用 Handler 处理请求 → Shutdown。
// 需要 config/config.yaml，所以本示例只编译、不运行。
func ExampleNew() {
	a, err := app.New(context.Background(), app.Options{
		ConfigFile: "config/config.yaml",
		EnvFile:    ".env.example",
		Modules:    []app.Module{helloModule()},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	ctx := context.Background()
	defer func() {
		if err := a.Shutdown(ctx); err != nil {
			fmt.Println(err)
		}
	}()
	if err := a.Boot(ctx); err != nil {
		fmt.Println(err)
		return
	}

	srv := httptest.NewServer(a.Handler())
	defer srv.Close()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/hello", nil)
	if err != nil {
		fmt.Println(err)
		return
	}
	req.Header.Set("Accept-Language", "zh-CN")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		fmt.Println(err)
		return
	}
	defer resp.Body.Close()
	fmt.Println(resp.StatusCode)
}

// Command 返回根命令，可以在测试里直接执行子命令。
// 需要 config/config.yaml，所以本示例只编译、不运行。
func ExampleCommand() {
	cmd := app.Command(app.Options{Modules: []app.Module{helloModule()}})
	cmd.SetArgs([]string{"config", "check", "--config", "config/config.yaml"})
	if err := cmd.Execute(); err != nil {
		fmt.Println(err)
	}
}
