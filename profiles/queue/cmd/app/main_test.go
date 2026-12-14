package main

import (
	"bytes"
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
// 业务库和队列库的路径都相对当前目录，调用方在临时目录中运行，不在源码目录里留下文件。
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

// TestApp 先提交一个混合批次，确认入队不等于入库，再运行真实消费者验证去重、死信和图书读写，
// 最后用命令行查看、重新处理死信。
func TestApp(t *testing.T) {
	opts := testOptions(t)
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("runtime", 0o755))
	run := func(args ...string) string {
		t.Helper()
		// 每次命令都像独立进程一样组装模块，避免改写 HTTP 实例持有的服务。
		o := opts
		o.Modules = options().Modules
		cmd := app.Command(o)
		cmd.SetArgs(args)
		var out bytes.Buffer
		cmd.SetOut(&out)
		require.NoError(t, cmd.ExecuteContext(t.Context()), strings.Join(args, " "))
		return out.String()
	}
	run("migrate", "up")
	run("queue", "topic", "create", "--all")
	run("queue", "consumer", "create", "--all")
	require.FileExists(t, "runtime/app.db")
	require.FileExists(t, "runtime/queue.db")

	a, err := app.New(opts)
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, a.Shutdown(ctx))
	})
	require.Nil(t, a.Cache)
	require.Nil(t, a.Redis)
	require.NoError(t, a.Boot(t.Context()))
	request := func(method, path, body string, status int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequestWithContext(t.Context(), method, path, strings.NewReader(body))
		a.Handler().ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())
		return rec.Body.String()
	}
	request(http.MethodGet, "/healthz", "", http.StatusOK)
	request(http.MethodGet, "/readyz", "", http.StatusOK)
	request(http.MethodPost, "/books/import", `{}`, http.StatusBadRequest)
	request(http.MethodPost, "/books/import", `[]`, http.StatusUnprocessableEntity)
	batch := `[
		{"isbn":"978-0-13-235088-4","title":"Clean Code"},
		{"isbn":"9780132350884","title":"Duplicate"},
		{"isbn":"invalid","title":"Invalid Book"}
	]`
	got := request(http.MethodPost, "/books/import", batch, http.StatusAccepted)
	require.JSONEq(t, `{"accepted":3}`, got)
	assert.JSONEq(t, `{"items":[],"total":0,"page":1,"size":20}`, request(http.MethodGet, "/books", "", http.StatusOK))
	q := a.Queue.MustConnection("main")
	lag, err := q.Lag(t.Context(), groupImporter)
	require.NoError(t, err)
	require.EqualValues(t, 3, sumLag(lag))

	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.Queue.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		assert.NoError(t, <-done)
	})
	wait := func() {
		t.Helper()
		require.EventuallyWithT(t, func(c *assert.CollectT) {
			lag, err := q.Lag(t.Context(), groupImporter)
			require.NoError(c, err)
			pending, err := q.DeadLetterPending(t.Context(), groupImporter)
			require.NoError(c, err)
			assert.Zero(c, sumLag(lag), "messages still to handle")
			assert.EqualValues(c, 1, sumPending(pending), "dead letters")
		}, 15*time.Second, 100*time.Millisecond)
	}
	wait()
	dead, err := q.DeadLetters(t.Context(), groupImporter, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, "invalid", dead[0].Message.Key)
	assert.Equal(t, "book.import", dead[0].Message.Topic)
	assert.Equal(t, 1, dead[0].Attempts, "invalid data must not be retried")
	assert.Contains(t, dead[0].Error, "isbn13")
	var list struct {
		Items []struct {
			ISBN  string `json:"isbn"`
			Title string `json:"title"`
		} `json:"items"`
	}
	require.NoError(t, json.Unmarshal([]byte(run("book", "list")), &list))
	require.Len(t, list.Items, 1)
	assert.Equal(t, "9780132350884", list.Items[0].ISBN)
	assert.Equal(t, "Clean Code", list.Items[0].Title)
	assert.JSONEq(t, run("book", "get", "1"), request(http.MethodGet, "/books/1", "", http.StatusOK))
	request(http.MethodPut, "/books/1", `{"title":"  "}`, http.StatusUnprocessableEntity)
	updated := request(http.MethodPut, "/books/1", `{"title":"Edited"}`, http.StatusOK)
	require.Contains(t, updated, `"title":"Edited"`)

	// CLI 再次提交同一 ISBN，不能覆盖已经修改的书名。
	require.NoError(t, os.WriteFile("books.json", []byte(`[{"isbn":"9780132350884","title":"Original"}]`), 0o600))
	require.JSONEq(t, `{"accepted":1}`, run("book", "import", "books.json"))
	wait()
	assert.JSONEq(t, updated, request(http.MethodGet, "/books/1", "", http.StatusOK))
	request(http.MethodDelete, "/books/1", "", http.StatusNoContent)
	request(http.MethodGet, "/books/1", "", http.StatusNotFound)

	// 无效的书号重新处理还是失败，死信留着；跳过后不再待处理。
	assert.Contains(t, run("queue", "dead-letter", "show", groupImporter), "isbn13")
	o := opts
	o.Modules = options().Modules
	cmd := app.Command(o)
	cmd.SetArgs([]string{"queue", "dead-letter", "replay", groupImporter, "--all"})
	cmd.SetOut(io.Discard)
	cmd.SetErr(io.Discard)
	require.Error(t, cmd.ExecuteContext(t.Context()))
	run("queue", "dead-letter", "skip", groupImporter, "--all")
	pending, err := q.DeadLetterPending(t.Context(), groupImporter)
	require.NoError(t, err)
	assert.Zero(t, sumPending(pending))
}

// groupImporter 是 config/config.yaml 里 book 模块的消费组。
const groupImporter = "book.importer"

// sumLag 返回各分区积压的总条数。
func sumLag(lag []mqueue.PartitionLag) int64 {
	var n int64
	for _, l := range lag {
		n += l.Lag
	}
	return n
}

// sumPending 返回各分区待处理死信的总条数。
func sumPending(pending []mqueue.DeadLetterPending) int64 {
	var n int64
	for _, p := range pending {
		n += p.Pending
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
