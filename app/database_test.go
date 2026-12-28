package app

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mjob"
	"github.com/qq1060656096/drugox/mqueue"
)

func TestDefaultDatabaseAtEntry(t *testing.T) {
	config := strings.Replace(sqliteDatabase(t), "local:", "default:", 1)
	var boot, handled int
	check := func(ctx context.Context) error {
		db, err := mdb.Default.DB(ctx)
		if err != nil {
			return err
		}
		handled++
		return db.Exec("SELECT 1").Error
	}
	module := Module{
		Name: "orders",
		Boot: func(ctx context.Context, a *App) error {
			db, err := mdb.Default.DB(ctx)
			if err != nil {
				return err
			}
			require.Same(t, a.DB.MustDefault().DB().Statement.ConnPool, db.Statement.ConnPool)
			boot++
			return nil
		},
		Routes: func(r chi.Router, _ *App) {
			r.Get("/orders", func(w http.ResponseWriter, r *http.Request) {
				require.NoError(t, check(r.Context()))
				w.WriteHeader(http.StatusNoContent)
			})
		},
		Jobs: func(*App) []mjob.Job { return []mjob.Job{{Name: "sync", Run: check}} },
		Commands: func(context.Context, *App) []*cobra.Command {
			return []*cobra.Command{{Use: "orders", RunE: func(cmd *cobra.Command, _ []string) error { return check(cmd.Context()) }}}
		},
	}
	a := newTestApp(t, config, module)
	require.NoError(t, a.Boot(t.Context()))
	require.Equal(t, http.StatusNoContent, serve(a.Handler(), "GET", "/orders", nil).Code)
	cfg, env := writeConfig(t, baseConfig(t)+config)
	for _, args := range [][]string{{"orders"}, {"job", "run", "orders:sync"}} {
		_, _, err := executeOptions(t, t.Context(), Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{module}}, args...)
		require.NoError(t, err)
	}
	require.Equal(t, 3, boot)
	require.Equal(t, 3, handled)
}

func TestDefaultDatabaseOptional(t *testing.T) {
	for _, cfg := range []string{"", sqliteDatabase(t)} {
		a := newTestApp(t, cfg)
		require.NoError(t, a.Boot(t.Context()))
		_, err := mdb.Default.DB(a.withDefault(t.Context()))
		require.ErrorIs(t, err, mdb.ErrDatabaseNotFound)
	}
}

// TestConsumerDefaultDatabase 验证队列在恢复消息上下文后仍能取得默认库。
func TestConsumerDefaultDatabase(t *testing.T) {
	f := newQueueFixture(t)
	f.opts.ConfigFile, f.opts.EnvFile = writeConfig(t, baseConfig(t)+strings.Replace(sqliteDatabase(t), "local:", "default:", 1)+queueConfig(newStore(t)))
	consumers := f.opts.Modules[0].Consumers
	result := make(chan error, 1)
	f.opts.Modules[0].Consumers = func(a *App) []Consumer {
		cs := consumers(a)
		cs[0].Handler = func(ctx context.Context, _ mqueue.TopicMessage) error {
			db, err := mdb.Default.DB(ctx)
			if err == nil {
				err = db.Exec("SELECT 1").Error
			}
			result <- err
			return nil
		}
		return cs
	}
	f.mustRun(t, "topic", "create", "--all")
	f.mustRun(t, "consumer", "create", "--all")
	f.send(t, "item")
	stop := f.consume(t, "order.inventory")
	defer stop()
	select {
	case err := <-result:
		require.NoError(t, err)
	case <-time.After(10 * time.Second):
		t.Fatal("consumer did not run")
	}
}
