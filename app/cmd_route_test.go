package app

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mconfig"
)

// noContent 是测试路由用的 handler，返回 204。
func noContent(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }

func TestRouteList(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t))
	user := Module{
		Name:   "user",
		Routes: func(r chi.Router, _ *App) { r.Get("/users/{id}", noContent) },
	}
	article := Module{
		Name: "article",
		Routes: func(r chi.Router, _ *App) {
			r.Get("/articles", noContent)
			r.Post("/articles", noContent)
			r.Route("/admin/articles", func(r chi.Router) {
				r.Post("/", noContent)
				r.Delete("/{id}", noContent)
			})
			r.HandleFunc("/any", noContent)
			r.Mount("/files", http.HandlerFunc(noContent))
			api := chi.NewRouter()
			api.Get("/ping", noContent)
			r.Mount("/api", api)
		},
	}

	t.Run("routes", func(t *testing.T) {
		early := Module{
			Name: "early",
			Boot: func(_ context.Context, a *App) error {
				a.Router.Get("/early", noContent) // 不在 Routes 里，直接在 a.Router 上注册
				return nil
			},
		}
		rec := &recorder{}
		shut := recordedModule("shut", rec, nil)
		shut.Routes = nil
		out, errOut, err := execute(t, testContext(t), []Module{user, article, early, shut}, "route", "list", "--config", cfg, "--env-file", env)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"METHOD  PATH                  MODULE\n"+
			"POST    /admin/articles/      article\n"+
			"DELETE  /admin/articles/{id}  article\n"+
			"*       /any                  article\n"+
			"GET     /api/ping             article\n"+
			"GET     /articles             article\n"+
			"POST    /articles             article\n"+
			"GET     /early                early\n"+
			"*       /files/*              article\n"+
			"GET     /healthz              -\n"+
			"GET     /readyz               -\n"+
			"GET     /users/{id}           user\n", out)
		assert.Empty(t, errOut)
		assert.Equal(t, []string{"boot shut", "shutdown shut"}, rec.take(), "the app is booted and shut down")
	})

	t.Run("overridden route keeps the first module", func(t *testing.T) {
		tag := Module{
			Name:   "tag",
			Routes: func(r chi.Router, _ *App) { r.Get("/users/{id}", noContent) },
		}
		out, _, err := execute(t, testContext(t), []Module{user, tag}, "route", "list", "--config", cfg, "--env-file", env)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"METHOD  PATH         MODULE\n"+
			"GET     /healthz     -\n"+
			"GET     /readyz      -\n"+
			"GET     /users/{id}  user\n", out)
	})

	t.Run("boot failure", func(t *testing.T) {
		boom := errors.New("boom")
		bad := Module{Name: "bad", Boot: func(context.Context, *App) error { return boom }}
		out, _, err := execute(t, testContext(t), []Module{bad}, "route", "list", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, boom)
		assert.Empty(t, out)
	})

	t.Run("config not found", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.yaml")
		out, _, err := execute(t, testContext(t), nil, "route", "list", "--config", missing, "--env-file", env)
		assert.ErrorIs(t, err, mconfig.ErrNotFound)
		assert.Empty(t, out)
	})

	t.Run("arguments", func(t *testing.T) {
		_, _, err := execute(t, testContext(t), nil, "route", "list", "extra")
		assert.Error(t, err)
	})

	t.Run("write error", func(t *testing.T) {
		cmd := Command(Options{})
		cmd.SetArgs([]string{"route", "list", "--config", cfg, "--env-file", env})
		cmd.SetOut(errWriter{})
		assert.ErrorIs(t, cmd.ExecuteContext(testContext(t)), errWrite)
	})

	t.Run("module command name is taken", func(t *testing.T) {
		dup := Module{Name: "dup", Commands: func(context.Context, *App) []*cobra.Command { return []*cobra.Command{{Use: "route"}} }}
		assert.PanicsWithValue(t, `app: command "route" of module dup has the name of a built-in command`, func() { Command(Options{Modules: []Module{dup}}) })
	})
}
