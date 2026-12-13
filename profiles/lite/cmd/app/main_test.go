package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
)

// TestApp 用模板的实际配置、迁移和临时库文件，验证命令行写入的数据能在另一次启动时通过 HTTP 读出。
func TestApp(t *testing.T) {
	opts := options()
	var err error
	opts.ConfigFile, err = filepath.Abs("../../config/config.yaml")
	require.NoError(t, err)
	opts.EnvFile, err = filepath.Abs("../../.env.example")
	require.NoError(t, err)
	opts.LookupEnv = func(string) (string, bool) { return "", false }
	t.Chdir(t.TempDir())
	require.NoError(t, os.Mkdir("runtime", 0o755))

	for _, args := range [][]string{{"migrate", "up"}, {"article", "create", "--title", "First"}} {
		cmd := app.Command(opts)
		cmd.SetArgs(args)
		cmd.SetOut(io.Discard)
		require.NoError(t, cmd.ExecuteContext(t.Context()), strings.Join(args, " "))
	}
	require.FileExists(t, "runtime/app.db")

	a, err := app.New(opts)
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, a.Shutdown(context.Background())) })
	require.Nil(t, a.Cache)
	require.Nil(t, a.Redis)
	require.NoError(t, a.Boot(t.Context()))

	get := func(path string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		return rec
	}
	assert.JSONEq(t, `{"status":"ok","checks":{"database":"ok"}}`, get("/readyz").Body.String())
	assert.Contains(t, get("/articles/1").Body.String(), `"title":"First"`)
}
