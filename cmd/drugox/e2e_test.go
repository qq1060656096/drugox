//go:build e2e

package main

import (
	"context"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles"
)

// TestE2E 对每个 profile（以后新增的自动覆盖）：用编译出的 drugox 生成项目（replace 到本仓库，需要网络下载依赖），
// 在生成的项目里 build、vet、test；再用 module new 生成模块、注册进 main.go，用 migrate new 加一个迁移，
// 重新 build、vet、test；有迁移的模板会在测试中检查迁移文件。
// hello、lite、queue 不需要外部服务，额外启动 serve 检查 /healthz；lite 还检查新项目直接启动、迁移后新模块能写入和读回，
// queue 先像 make migrate 一样建队列的表和 topic。
// standard、plus、saas 要 MySQL、Redis（plus、saas 还要 Kafka），只 build、vet、test，不启动。
//
//	go test -tags e2e -count=1 -timeout 15m ./cmd/drugox/...
func TestE2E(t *testing.T) {
	root, err := filepath.Abs("../..")
	require.NoError(t, err)
	drugox := filepath.Join(t.TempDir(), "drugox")
	run(t, root, "go", "build", "-o", drugox, "./cmd/drugox")

	list, err := profiles.List()
	require.NoError(t, err)
	require.NotEmpty(t, list)
	for _, p := range list {
		t.Run(p.Name, func(t *testing.T) {
			t.Parallel()
			dir := filepath.Join(t.TempDir(), "demo")
			run(t, "", drugox, "new", dir, "--profile", p.Name, "--mod-path", "example.com/demo", "--replace", root)
			if p.Name == "lite" {
				// 不先执行 make migrate，也不替新项目创建 runtime/，直接启动服务。
				t.Run("fresh serve", func(t *testing.T) {
					serve(t, dir)
					require.FileExists(t, filepath.Join(dir, "runtime", "app.db"))
				})
			}
			check(t, dir)

			run(t, dir, drugox, "module", "new", "order_item") // 不传 --profile，用 .drugox.yaml 记录的 profile
			register(t, dir, p, "order_item")
			run(t, dir, drugox, "migrate", "new", "order_item", "add_order_items_note")
			check(t, dir)

			switch p.Name {
			case "hello":
				serve(t, dir)
			case "lite":
				// 用生成的新模块写入并读回：覆盖实际迁移、改名后的命令和没有缓存的启动配置。
				serve(t, dir, []string{"migrate", "up"}, []string{"order_item", "create", "--title", "First"}, []string{"order_item", "get", "1"})
			case "queue":
				// 只执行 queue 分组：上面 migrate new 加在 default 分组的迁移，配置里没有对应的库
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "runtime"), 0o755))
				serve(t, dir, []string{"migrate", "up", "--group", "queue"}, []string{"queue", "topic", "create"})
			}
		})
	}
}

// check 在项目 dir 里执行 go build、go vet、go test。
func check(t *testing.T, dir string) {
	t.Helper()
	run(t, dir, "go", "build", "./...")
	run(t, dir, "go", "vet", "./...")
	run(t, dir, "go", "test", "-count=1", "./...")
}

// register 把 module new 生成的模块 name 注册进 cmd/app/main.go：在样板模块的导入后面加一行导入，
// 在 options() 的 Modules 里样板模块后面加上 <name>.Module()。
func register(t *testing.T, dir string, p profiles.Profile, name string) {
	t.Helper()
	file := filepath.Join(dir, "cmd/app/main.go")
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	src := string(data)

	tplImport := `"example.com/demo/` + p.ModuleTemplate + `"`
	tplCall := path.Base(p.ModuleTemplate) + ".Module()"
	require.Equal(t, 1, strings.Count(src, tplImport), src)
	require.Equal(t, 1, strings.Count(src, tplCall), src)
	src = strings.Replace(src, tplImport, tplImport+"\n\t\"example.com/demo/internal/module/"+name+"\"", 1)
	src = strings.Replace(src, tplCall, tplCall+", "+name+".Module()", 1)
	require.NoError(t, os.WriteFile(file, []byte(src), 0o644))
}

// serve 编译项目 dir 的应用，依次执行 setup 里的子命令，再在随机端口上启动 serve，
// 等 /healthz 返回 200。测试结束时发 SIGINT 关闭，10 秒内没退出就 kill。
func serve(t *testing.T, dir string, setup ...[]string) {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "app")
	run(t, dir, "go", "build", "-o", bin, "./cmd/app")
	for _, args := range setup {
		run(t, dir, bin, args...)
	}

	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	addr := l.Addr().String()
	require.NoError(t, l.Close())

	// 输出写进文件：exec 直接把文件交给子进程，读的时候不用和子进程同步
	logFile := filepath.Join(t.TempDir(), "serve.log")
	log, err := os.Create(logFile)
	require.NoError(t, err)
	t.Cleanup(func() { log.Close() })

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	cmd := exec.CommandContext(ctx, bin, "serve")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HTTP_ADDR="+addr)
	cmd.Stdout, cmd.Stderr = log, log
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	require.NoError(t, cmd.Start())
	// 启动失败时，健康检查和清理逻辑都需要等到进程退出。
	exited := make(chan struct{})
	var exitErr error
	go func() {
		exitErr = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		cancel() // 发 SIGINT，见 cmd.Cancel
		<-exited
		t.Logf("serve stopped: %v", exitErr)
	})

	output := func() string {
		data, _ := os.ReadFile(logFile)
		return string(data)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.After(time.Minute)
	for {
		select {
		case <-exited:
			t.Fatalf("serve exited early: %v\n%s", exitErr, output())
		case <-deadline:
			t.Fatalf("GET /healthz did not return 200 within 1m\n%s", output())
		case <-time.After(200 * time.Millisecond):
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
		require.NoError(t, err)
		resp, err := client.Do(req)
		if err != nil {
			continue // 还没开始监听
		}
		resp.Body.Close()
		require.Equal(t, http.StatusOK, resp.StatusCode, output())
		return
	}
}

// run 在目录 dir（为空时是当前目录）里执行命令，5 分钟超时，失败时输出命令的全部输出。
func run(t *testing.T, dir, name string, args ...string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	cmd.WaitDelay = 10 * time.Second
	start := time.Now()
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s (in %s, %s):\n%s", name, strings.Join(args, " "), dir, time.Since(start).Round(time.Millisecond), out)
	t.Logf("%s %s: %s", filepath.Base(name), strings.Join(args, " "), time.Since(start).Round(time.Millisecond))
}
