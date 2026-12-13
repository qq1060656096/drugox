//go:build integration || ragmodel

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/profiles/rag/internal/ragtest"
	"github.com/stretchr/testify/require"
)

type fixture struct {
	server *httptest.Server
	file   string
	opts   func() app.Options
}

// newFixture 用真实项目配置、命令、路由和迁移，仅替换服务地址。
func newFixture(t *testing.T, modelURL string) fixture {
	t.Helper()
	t.Setenv("DB_DEFAULT_DSN", ragtest.Database(t))
	t.Setenv("OLLAMA_URL", modelURL)
	cfg, err := filepath.Abs("../../config/config.yaml")
	require.NoError(t, err)
	env, err := filepath.Abs("../../.env.example")
	require.NoError(t, err)
	opts := func() app.Options { o := options(); o.ConfigFile = cfg; o.EnvFile = env; return o }
	for range 2 {
		cmd := app.Command(opts())
		cmd.SetArgs([]string{"migrate", "up"})
		require.NoError(t, cmd.ExecuteContext(t.Context()))
	}
	a, err := app.New(opts())
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		require.NoError(t, a.Shutdown(ctx))
	})
	require.NoError(t, a.Boot(t.Context()))
	srv := httptest.NewServer(a.Handler())
	t.Cleanup(srv.Close)
	return fixture{srv, filepath.Join(t.TempDir(), "manual.md"), opts}
}

func (f fixture) importText(t *testing.T, text string) error {
	t.Helper()
	require.NoError(t, os.WriteFile(f.file, []byte(text), 0600))
	cmd := app.Command(f.opts())
	cmd.SetArgs([]string{"rag", "import", "--source", "deploy", f.file})
	return cmd.ExecuteContext(t.Context())
}

func (f fixture) post(t *testing.T, path, question string, out any) {
	t.Helper()
	body, err := json.Marshal(map[string]string{"question": question})
	require.NoError(t, err)
	resp, err := f.server.Client().Post(f.server.URL+"/rag/"+path, "application/json", bytes.NewReader(body))
	require.NoError(t, err)
	defer resp.Body.Close()
	require.Equal(t, http.StatusOK, resp.StatusCode)
	require.NoError(t, json.NewDecoder(resp.Body).Decode(out))
}
