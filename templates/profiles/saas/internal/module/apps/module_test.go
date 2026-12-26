package apps

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mconfig"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
)

// config 是测试用的配置：本模块没有配置段，oauth 的中间件要签名密钥。
const config = `oauth:
  signing_secret: "0123456789abcdef0123456789abcdef"
  access_ttl: 1h
  refresh_ttl: 720h
`

// source 把 content 写成配置文件再读成配置源。
func source(t *testing.T, content string) *mconfig.Source {
	t.Helper()
	file := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(file, []byte(content), 0o600))
	src, err := mconfig.Load(file)
	require.NoError(t, err)
	return src
}

// TestModule 检查模块的声明，以及 Boot 之后命令、接口用的都是应用的公共库：命令按编号找得到租户，
// RequireApp 的中间件看得到命令开通的应用。
func TestModule(t *testing.T) {
	m := Module()
	assert.Equal(t, "apps", m.Name)
	assert.Equal(t, []string{"tenants", "oauth"}, m.Requires)
	require.ErrorContains(t, m.Boot(t.Context(), &app.App{}), "apps: database must be configured")

	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	require.ErrorContains(t, m.Boot(t.Context(), &app.App{DB: dbs, Config: source(t, "oauth:\n  signing_secret: short\n")}),
		"oauth.signing_secret")
	a := &app.App{DB: dbs, Config: source(t, config)}
	require.NoError(t, m.Boot(t.Context(), a))

	for _, args := range [][]string{
		{"create", "shop", "--name", "Shop"},
		{"publish", "shop"},
		{"grant", "SHOP3", "shop"},
	} {
		cmds := m.Commands(t.Context(), a)
		require.Len(t, cmds, 1)
		assert.Equal(t, "apps", cmds[0].Name())
		var out bytes.Buffer
		cmds[0].SetOut(&out)
		cmds[0].SetArgs(args)
		require.NoError(t, cmds[0].ExecuteContext(t.Context()), args)
		assert.Contains(t, out.String(), `"code": "shop"`)
	}

	r := chi.NewRouter()
	m.Routes(r, a)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/tenant/app-store", nil))
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "the routes require a login")

	requireShop, err := RequireApp(a, "shop")
	require.NoError(t, err)
	h := requireShop(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	for id, want := range map[uint64]int{3: http.StatusNoContent, 1: http.StatusForbidden} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequestWithContext(idbtest.Context(t, id), http.MethodGet, "/", nil))
		assert.Equal(t, want, rec.Code, "tenant %d", id)
	}

	_, err = RequireApp(&app.App{}, "shop")
	require.ErrorContains(t, err, "apps: database must be configured")
}
