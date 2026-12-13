package webhook

import (
	"errors"
	"github.com/go-chi/chi/v5"
	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
	_ "github.com/qq1060656096/drugox/mqueue/database"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"testing/iotest"
	"time"
)

func TestModuleWiring(t *testing.T) {
	mod := Module()
	require.Equal(t, "webhook", mod.Name)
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
	require.Equal(t, "webhook_process", consumers[0].Name)
	require.Equal(t, []string{"webhook_received"}, consumers[0].Topics)
	cfg := mqueue.Config{Connections: map[string]mqueue.ConnectionConfig{"local": {Driver: "database", Options: map[string]any{"group": "default"}}}, Topics: map[string]mqueue.TopicConfig{"webhook_received": {Connection: "local", Partitions: 1, Retention: new(time.Duration)}}}
	q, err := mqueue.New(cfg, mqueue.Env{DB: db.Conn}, nil)
	require.NoError(t, err)
	a.Queue = q
	t.Cleanup(func() { require.NoError(t, q.Close()) })
	require.NoError(t, mod.Boot(t.Context(), a))
	r := chi.NewRouter()
	mod.Routes(r, a)
	require.True(t, r.Match(chi.NewRouteContext(), "POST", "/webhooks/test"))
	require.NoError(t, consumers[0].Handler(t.Context(), mqueue.Message{Topic: "webhook_received", Key: "test", Position: "0", Value: []byte(`{}`)}))
	want := errors.New("body interrupted")
	req := httptest.NewRequest("POST", "/webhooks/test", iotest.ErrReader(want))
	require.ErrorIs(t, handleReceive(nil)(httptest.NewRecorder(), req), want)
}
