//go:build e2e

// 端到端测试：用编译出的 drugox 在临时目录生成项目（--replace 到本仓库，第一次运行要下载依赖），
// 在项目里 build、vet、test，再编译应用，按项目 README 的步骤走一遍业务，检查需求文档每个场景的结果。
// 不写 --profile 的项目是空项目 empty；只有 tenant-db 和 saas 的项目分租户（有 internal/infra/idb）：
// tenant-db 按 --tenant-id、x-tenant-id 认租户，saas 要先注册、登录，按 access token 认。
// 只用 SQLite 和数据库队列，要 Kafka 的 TestE2EExistingKafka 用测试进程里的 kfake，不需要外部服务；
// MySQL、Redis、Kafka 的组合只编译和跑单元测试（TestE2EMatrix）。
//
//	go test -tags e2e -count=1 -timeout 30m ./cmd/drugox/
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

var (
	// repoRoot 是本仓库的根目录，生成的项目 replace 到它。
	repoRoot string
	// drugoxBin 是编译出的 drugox。
	drugoxBin string
)

func TestMain(m *testing.M) {
	os.Exit(func() int {
		root, err := filepath.Abs("../..")
		if err != nil {
			panic(err)
		}
		repoRoot = root
		dir, err := os.MkdirTemp("", "drugox-e2e-")
		if err != nil {
			panic(err)
		}
		defer os.RemoveAll(dir)
		drugoxBin = filepath.Join(dir, "drugox")
		cmd := exec.Command("go", "build", "-o", drugoxBin, "./cmd/drugox")
		cmd.Dir = root
		if out, err := cmd.CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "build drugox: %v\n%s", err, out)
			return 1
		}
		return m.Run()
	}())
}

// demoModule 是 newProject 生成的项目的 module 路径。
const demoModule = "example.com/demo"

// project 是一个生成的项目。
type project struct {
	t   *testing.T
	dir string
	bin string // 编译出的应用，build 之后才有
}

// newProject 用 drugox new 在临时目录生成 module 为 demoModule 的项目，args 是其他参数；不带 --profile 时是空项目 empty。
func newProject(t *testing.T, args ...string) *project {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	run(t, "", drugoxBin, append([]string{"new", dir, "-m", demoModule, "--replace", repoRoot}, args...)...)
	return &project{t: t, dir: dir}
}

// check 在项目里执行 go build、go vet、go test。
func (p *project) check() {
	p.t.Helper()
	run(p.t, p.dir, "go", "build", "./...")
	run(p.t, p.dir, "go", "vet", "./...")
	run(p.t, p.dir, "go", "test", "-count=1", "./...")
}

// moduleNew 用项目固定的 go tool drugox 生成模块 name，args 是其他参数。hello 的项目没有 go tool drugox，不能用。
func (p *project) moduleNew(name string, args ...string) string {
	p.t.Helper()
	return run(p.t, p.dir, "go", append([]string{"tool", "drugox", "module", "new", name}, args...)...)
}

// publicProducts 确认 saas 项目的登录检查发现了刚生成的模块 product 不用登录，再把它的接口写进 publicRoutes。
func (p *project) publicProducts() {
	p.t.Helper()
	stdout, stderr, err := runIn(p.dir, "go", "test", "./cmd/app")
	require.Error(p.t, err, "the routes of a new module need no login")
	require.Contains(p.t, stdout+stderr, "GET /products/{id} works without login")

	const list = "var publicRoutes = []string{\n"
	src := p.read("cmd/app/routes_test.go")
	require.Contains(p.t, src, list)
	p.write("cmd/app/routes_test.go", strings.Replace(src, list, list+`	"GET /products",
	"POST /products",
	"GET /products/{id}",
	"PUT /products/{id}",
	"DELETE /products/{id}",
`, 1))
}

// build 编译项目的应用。
func (p *project) build() {
	p.t.Helper()
	p.bin = filepath.Join(p.t.TempDir(), "app")
	run(p.t, p.dir, "go", "build", "-o", p.bin, "./cmd/app")
}

// init 执行 make init：迁移、建 topic 和消费组。
func (p *project) init() {
	p.t.Helper()
	run(p.t, p.dir, "make", "init")
}

// app 执行应用的子命令，要求成功，返回标准输出。
func (p *project) app(args ...string) string {
	p.t.Helper()
	stdout, stderr, err := p.exec(args...)
	require.NoError(p.t, err, "app %s:\n%s%s", strings.Join(args, " "), stdout, stderr)
	return stdout
}

// job 执行一次任务，要求成功，返回它的日志：serve 等常驻的服务以外的命令，日志写在标准错误。
func (p *project) job(name string) string {
	p.t.Helper()
	stdout, stderr, err := p.exec("job", "run", name)
	require.NoError(p.t, err, "app job run %s:\n%s%s", name, stdout, stderr)
	return stderr
}

// appFails 执行应用的子命令，要求失败，返回标准输出和标准错误。
func (p *project) appFails(args ...string) string {
	p.t.Helper()
	stdout, stderr, err := p.exec(args...)
	require.Error(p.t, err, "app %s should fail:\n%s%s", strings.Join(args, " "), stdout, stderr)
	return stdout + stderr
}

// exec 执行应用的子命令。
func (p *project) exec(args ...string) (stdout, stderr string, err error) {
	p.t.Helper()
	require.NotEmpty(p.t, p.bin, "build the app first")
	ctx, cancel := context.WithTimeout(p.t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, p.bin, args...)
	cmd.Dir = p.dir
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

// edit 把项目文件 name 里唯一的 old 换成 new。
func (p *project) edit(name, old, new string) {
	p.t.Helper()
	text := p.read(name)
	require.Equal(p.t, 1, strings.Count(text, old), "%s contains %q once", name, old)
	p.write(name, strings.Replace(text, old, new, 1))
}

// read 返回项目文件 name（/ 分隔）的内容。
func (p *project) read(name string) string {
	p.t.Helper()
	data, err := os.ReadFile(filepath.Join(p.dir, filepath.FromSlash(name)))
	require.NoError(p.t, err)
	return string(data)
}

// write 把 content 写进项目文件 name，上级目录不存在时创建。
func (p *project) write(name, content string) {
	p.t.Helper()
	require.NoError(p.t, os.MkdirAll(filepath.Dir(filepath.Join(p.dir, filepath.FromSlash(name))), 0o755))
	require.NoError(p.t, os.WriteFile(filepath.Join(p.dir, filepath.FromSlash(name)), []byte(content), 0o644))
}

// files 返回项目目录 dir（/ 分隔）下的文件名。
func (p *project) files(dir string) []string {
	p.t.Helper()
	entries, err := os.ReadDir(filepath.Join(p.dir, filepath.FromSlash(dir)))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(p.t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// proc 是一个后台运行的应用进程（serve 或消费者）。
type proc struct {
	t      *testing.T
	log    string
	cancel context.CancelFunc
	exited chan struct{}
	err    error
	once   sync.Once
}

// start 在后台执行应用的子命令，env 是额外的环境变量。测试结束时自动 stop。
func (p *project) start(env []string, args ...string) *proc {
	p.t.Helper()
	require.NotEmpty(p.t, p.bin, "build the app first")
	logFile := filepath.Join(p.t.TempDir(), "app.log")
	f, err := os.Create(logFile)
	require.NoError(p.t, err)
	ctx, cancel := context.WithCancel(context.Background())
	cmd := exec.CommandContext(ctx, p.bin, args...)
	cmd.Dir = p.dir
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdout, cmd.Stderr = f, f
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	require.NoError(p.t, cmd.Start())
	pr := &proc{t: p.t, log: logFile, cancel: cancel, exited: make(chan struct{})}
	go func() {
		pr.err = cmd.Wait()
		f.Close()
		close(pr.exited)
	}()
	p.t.Cleanup(pr.stop)
	return pr
}

// stop 发 SIGINT 并等进程退出，可以重复调用。
func (pr *proc) stop() {
	pr.once.Do(func() {
		pr.cancel()
		<-pr.exited
	})
}

// output 返回进程到目前为止的输出。
func (pr *proc) output() string {
	data, _ := os.ReadFile(pr.log)
	return string(data)
}

// server 是一个运行中的 serve。
type server struct {
	*proc
	url string
}

// serve 在随机端口启动 serve，等 /healthz 返回 200。
func (p *project) serve() *server {
	p.t.Helper()
	addr := freeAddr(p.t)
	s := &server{proc: p.start([]string{"HTTP_ADDR=" + addr}, "serve"), url: "http://" + addr}
	waitFor(p.t, time.Minute, func() (bool, string) {
		select {
		case <-s.exited:
			p.t.Fatalf("serve exited early: %v\n%s", s.err, s.output())
		default:
		}
		resp, err := http.Get(s.url + "/healthz")
		if err != nil {
			return false, err.Error()
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK, resp.Status
	})
	return s
}

// freeAddr 返回本机一个没人监听的地址。
func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	require.NoError(t, l.Close())
	return l.Addr().String()
}

// consume 在后台运行所有消费组的消费者。
func (p *project) consume() *proc {
	p.t.Helper()
	return p.start(nil, "queue", "consumer", "run", "--all")
}

// call 发一个 HTTP 请求，body 不为 nil 时编码成 JSON；header 是成对的请求头名和值。
// 默认带 Accept-Language: en，返回状态码和响应体。
func call(t *testing.T, method, url string, body any, header ...string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		require.NoError(t, err)
		r = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(t.Context(), method, url, r)
	require.NoError(t, err)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept-Language", "en")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, string(data)
}

// expect 发请求并要求状态码是 status，返回响应体。
func expect(t *testing.T, status int, method, url string, body any, header ...string) string {
	t.Helper()
	got, resp := call(t, method, url, body, header...)
	require.Equal(t, status, got, "%s %s: %s", method, url, resp)
	return resp
}

// decode 把 s 里的第一个 JSON 值解码成 T；s 前面可以有日志行。
func decode[T any](t *testing.T, s string) T {
	t.Helper()
	i := strings.IndexAny(s, "{[")
	for i > 0 && s[i-1] != '\n' {
		j := strings.IndexAny(s[i+1:], "{[")
		require.GreaterOrEqual(t, j, 0, "no JSON in %q", s)
		i += j + 1
	}
	require.GreaterOrEqual(t, i, 0, "no JSON in %q", s)
	var v T
	require.NoError(t, json.NewDecoder(strings.NewReader(s[i:])).Decode(&v), s)
	return v
}

// waitFor 每 200ms 检查一次 cond，直到它返回 true；超过 timeout 时失败，带上 cond 最后一次的说明。
func waitFor(t *testing.T, timeout time.Duration, cond func() (bool, string)) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		ok, msg := cond()
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("condition not met within %s: %s", timeout, msg)
		}
		time.Sleep(200 * time.Millisecond)
	}
}

// tableSum 把表格 out（第一行是表头）里第一列是 key 的行的 column 列加起来。
func tableSum(t *testing.T, out, key, column string) int {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	require.NotEmpty(t, lines)
	col := -1
	for i, h := range strings.Fields(lines[0]) {
		if h == column {
			col = i
		}
	}
	require.GreaterOrEqual(t, col, 0, "column %s in %q", column, out)
	sum := 0
	for _, line := range lines[1:] {
		f := strings.Fields(line)
		if len(f) > col && f[0] == key {
			n, err := strconv.Atoi(f[col])
			require.NoError(t, err, line)
			sum += n
		}
	}
	return sum
}

// run 在目录 dir（为空时是当前目录）里执行命令，5 分钟超时，失败时带上命令的全部输出；返回输出。
func run(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "DRUGOX_LANG=en")
	cmd.WaitDelay = 10 * time.Second
	start := time.Now()
	out, err := cmd.CombinedOutput()
	require.NoError(t, err, "%s %s (in %s, %s):\n%s", name, strings.Join(args, " "), dir, time.Since(start).Round(time.Millisecond), out)
	t.Logf("%s %s: %s", filepath.Base(name), strings.Join(args, " "), time.Since(start).Round(time.Millisecond))
	return string(out)
}

// runIn 在目录 dir 里执行命令，返回标准输出、标准错误和错误。
func runIn(dir, name string, args ...string) (stdout, stderr string, err error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "DRUGOX_LANG=en")
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	return out.String(), errOut.String(), err
}

// removeAll 删除项目里的文件或目录 name（/ 分隔）。
func removeAll(p *project, name string) error {
	return os.RemoveAll(filepath.Join(p.dir, filepath.FromSlash(name)))
}

// itoa 把 ID 转成字符串。
func itoa(id uint64) string { return strconv.FormatUint(id, 10) }

// list 是分页列表的响应。
type list[T any] struct {
	Items []T   `json:"items"`
	Total int64 `json:"total"`
}

// TestE2EMatrix 对需要 MySQL、PostgreSQL、SQL Server、Oracle、Redis、Kafka 的组合只生成、加几个带不同功能的模块、
// 编译和跑单元测试：没设 IDB_TEST_<数据库>_DSN（见项目的 idbtest 包）时连数据库的测试跳过。
// 不写 --profile 的组合是空项目 empty；hello 没有数据库、不能选能力，在 TestE2EHello 里。
// Oracle 的项目要 cgo，编译要有 C 编译器，不用装 Oracle Instant Client。
func TestE2EMatrix(t *testing.T) {
	combos := []struct {
		args    []string
		modules [][]string // 每个模块的 module new 参数，第一个是模块名
	}{
		{[]string{"--db", "mysql", "--cache", "redis", "--queue", "kafka"},
			[][]string{{"product"}, {"order", "--with-queue", "--with-job"}}},
		{[]string{"--db", "mysql", "--cache", "redis", "--queue", "database"},
			[][]string{{"product", "--with-queue", "--with-job"}, {"receipt", "--consume", "product.created"}}},
		{[]string{"--cache", "redis", "--queue", "kafka"}, [][]string{{"product", "--with-queue"}}},
		{[]string{"--profile", "queue", "--queue", "kafka"}, [][]string{{"product", "--with-queue"}}},
		{[]string{"--profile", "standard-queue", "--db", "mysql", "--cache", "redis", "--queue", "kafka"}, [][]string{{"product", "--with-job"}}},
		{[]string{"--profile", "tenant-db", "--db", "mysql", "--cache", "redis", "--queue", "kafka"},
			[][]string{{"product", "--with-queue", "--with-job"}}},
		{[]string{"--db", "postgres", "--cache", "memory", "--queue", "kafka"},
			[][]string{{"product"}, {"order", "--with-queue", "--with-job"}, {"receipt", "--consume", "mall.order.confirm_due"}}},
		{[]string{"--profile", "tenant-db", "--db", "postgres"}, [][]string{{"product", "--with-queue", "--with-job"}}},
		{[]string{"--profile", "standard-queue", "--db", "sqlserver", "--cache", "redis", "--queue", "database"}, [][]string{{"product", "--with-job"}}},
		{[]string{"--profile", "tenant-db", "--db", "sqlserver"}, [][]string{{"product", "--with-queue"}}},
		{[]string{"--profile", "tenant-db", "--db", "oracle"}, [][]string{{"product", "--with-queue", "--with-job"}}},
		{[]string{"--profile", "saas", "--db", "mysql", "--cache", "redis", "--queue", "kafka"}, [][]string{{"product"}}},
		{[]string{"--profile", "saas", "--db", "postgres"}, [][]string{{"product"}}},
		{[]string{"--profile", "saas", "--db", "sqlserver"}, [][]string{{"product"}}},
		{[]string{"--profile", "saas", "--db", "oracle"}, [][]string{{"product"}}},
		{[]string{"--profile", "standard", "--db", "oracle", "--cache", "redis", "--queue", "kafka"},
			[][]string{{"product", "--with-queue", "--with-job"}}},
	}
	for _, c := range combos {
		t.Run(strings.Join(c.args, " "), func(t *testing.T) {
			t.Parallel()
			p := newProject(t, c.args...)
			for _, m := range c.modules {
				p.moduleNew(m[0], m[1:]...)
			}
			if slices.Contains(c.args, "saas") {
				p.publicProducts()
			}
			p.check()
		})
	}
}
