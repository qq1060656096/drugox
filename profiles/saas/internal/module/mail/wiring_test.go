package mail

import (
	"github.com/go-chi/chi/v5"
	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
	_ "github.com/qq1060656096/drugox/mqueue/database"
	"github.com/stretchr/testify/require"
	"path/filepath"
	"testing"
	"time"
)

func TestModuleWiring(t *testing.T) {
	mod := Module()
	require.Equal(t, "mail", mod.Name)
	db, err := mdb.New(mdb.Config{"default": {"default": {Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"}}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Close()) })
	a := &app.App{DB: db}
	logs, err := mlog.New(mlog.Config{Outputs: []mlog.OutputConfig{{Driver: "console"}}})
	require.NoError(t, err)
	a.Log = logs
	t.Cleanup(func() { require.NoError(t, logs.Close()) })
	consumers := mod.Consumers(a)
	require.Len(t, consumers, 1)
	require.Equal(t, "mail_deliver", consumers[0].Name)
	require.Equal(t, []string{"mail_send"}, consumers[0].Topics)
	cfg := mqueue.Config{Connections: map[string]mqueue.ConnectionConfig{"local": {Driver: "database", Options: map[string]any{"group": "default"}}}, Topics: map[string]mqueue.TopicConfig{"mail_send": {Connection: "local", Partitions: 1, Retention: new(time.Duration)}}}
	q, err := mqueue.New(cfg, mqueue.Env{DB: db.Conn}, nil)
	require.NoError(t, err)
	a.Queue = q
	t.Cleanup(func() { require.NoError(t, q.Close()) })
	require.NoError(t, mod.Boot(t.Context(), a))
	r := chi.NewRouter()
	mod.Routes(r, a)
	require.True(t, r.Match(chi.NewRouteContext(), "POST", "/mails"))
	require.NoError(t, consumers[0].Handler(t.Context(), mqueue.Message{Topic: "mail_send", Key: "test", Position: "0", Value: []byte(`{"to":"test@example.com","subject":"hi"}`)}))
}
