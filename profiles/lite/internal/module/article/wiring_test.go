package article

import (
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 SQLite 驱动
)

// TestModuleWiring 检查只配置数据库就能启动模块，并注册路由和命令。
func TestModuleWiring(t *testing.T) {
	mod := Module()
	require.Equal(t, "article", mod.Name)
	db, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "test.db")}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	a := &app.App{DB: db}
	cmds := mod.Commands(a)
	require.Len(t, cmds, 1)
	require.NoError(t, mod.Boot(t.Context(), a))
	r := chi.NewRouter()
	mod.Routes(r, a)
	require.True(t, r.Match(chi.NewRouteContext(), "POST", "/articles"))
	cmds[0].SetArgs([]string{"create"})
	require.ErrorContains(t, cmds[0].ExecuteContext(t.Context()), "title")
}
