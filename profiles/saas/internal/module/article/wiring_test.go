package article

import (
	"github.com/go-chi/chi/v5"
	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mcache"
	_ "github.com/qq1060656096/drugox/mcache/memory"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestModuleWiring(t *testing.T) {
	mod := Module()
	require.Equal(t, "article", mod.Name)
	db, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite", DSN: ":memory:"}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	a := &app.App{DB: db}
	cmds := mod.Commands(a)
	require.Len(t, cmds, 1)
	cache, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{"tenant": {Driver: "memory"}}}, mcache.Env{})
	require.NoError(t, err)
	a.Cache = cache
	t.Cleanup(func() { require.NoError(t, cache.Close()) })
	require.NoError(t, mod.Boot(t.Context(), a))
	r := chi.NewRouter()
	mod.Routes(r, a)
	require.True(t, r.Match(chi.NewRouteContext(), "POST", "/articles"))
	cmds[0].SetArgs([]string{"create", "--tenant", "demo"})
	require.ErrorContains(t, cmds[0].ExecuteContext(t.Context()), "title")
}
