package app

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/require"
)

var errQueueTest = errors.New("queue operation failed")

type failingQueueConn struct {
	mqueue.Conn
	fault   string
	topics  []mqueue.TopicSpec
	reads   int
	created bool // 调用过 CreateTopics
}

func init() {
	mqueue.Register("app_fault", func(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
		return &failingQueueConn{fault: cfg.Options["fault"].(string), topics: cfg.Topics}, nil
	})
}
func (c *failingQueueConn) CreateTopics(context.Context, []mqueue.TopicSpec) error {
	c.created = true
	if c.fault == "create" {
		return errQueueTest
	}
	return nil
}
func (c *failingQueueConn) Topics(_ context.Context, names []string) ([]mqueue.TopicStatus, error) {
	if c.fault == "list" || c.fault == "list_after_create" && c.created {
		return nil, errQueueTest
	}
	var rows []mqueue.TopicStatus
	for _, n := range names {
		for _, s := range c.topics {
			if s.Name == n {
				rows = append(rows, mqueue.TopicStatus{Name: n, Exists: true, Partitions: s.Partitions})
			}
		}
	}
	return rows, nil
}
func (c *failingQueueConn) Lag(context.Context, string, []string) ([]mqueue.PartitionLag, error) {
	c.reads++
	if c.reads > 1 {
		return nil, errQueueTest
	}
	return []mqueue.PartitionLag{{Partition: 0}, {Partition: 1}}, nil
}
func (c *failingQueueConn) Close() error {
	if c.fault == "close" {
		return errQueueTest
	}
	return nil
}
func (c *failingQueueConn) Read(context.Context, string, int, string, int) ([]mqueue.Record, error) {
	return nil, nil
}

type failedProgressWriter struct{}

func (failedProgressWriter) Write([]byte) (int, error) { return 0, errQueueTest }

func TestQueueCommandBackendFailures(t *testing.T) {
	options := func(t *testing.T, fault string) Options {
		cfg := strings.Replace(deadLetterConfig(t), "driver: database, group: queue, poll_interval: 20ms, heartbeat_interval: 50ms", "driver: app_fault, fault: "+fault, 1)
		path, _ := writeConfig(t, baseConfig(t)+cfg)
		return Options{ConfigFile: path, Modules: []Module{failingModule(new(atomic.Bool), nil)}, LookupEnv: noEnv}
	}
	for _, tc := range []struct {
		fault string
		args  []string
	}{
		{"create", []string{"topic", "create", "--all"}},
		{"list", []string{"topic", "create", "--all"}},
		{"list_after_create", []string{"topic", "create", "--all"}},
		{"create", []string{"topic", "create", "payments", "--partitions", "1"}},
		{"close", []string{"topic", "list"}},
		{"lag", []string{"dead-letter", "show", "order_mail"}},
	} {
		t.Run(tc.fault+" "+strings.Join(tc.args, " "), func(t *testing.T) {
			_, _, err := executeOptions(t, t.Context(), options(t, tc.fault), append([]string{"queue"}, tc.args...)...)
			require.ErrorIs(t, err, errQueueTest)
		})
	}
	t.Run("partition filter", func(t *testing.T) {
		opts := options(t, "lag")
		a, err := New(opts)
		require.NoError(t, err)
		cleanupShutdown(t, a)
		n, err := pendingDeadLetters(t.Context(), a.Queue, "order_mail", []int{1})
		require.NoError(t, err)
		require.Zero(t, n)
	})
	t.Run("invalid app configuration", func(t *testing.T) {
		cmd := &cobra.Command{}
		cmd.SetContext(t.Context())
		err := withQueue(t.Context(), cmd, &Options{ConfigFile: t.TempDir()}, func(*mqueue.Manager) error { t.Fatal("unexpected callback"); return nil })
		require.Error(t, err)
	})
	t.Run("progress output fails", func(t *testing.T) {
		opts := options(t, "write")
		want := errors.New("partial progress")
		cmd := advanceCommand(t.Context(), &opts, advanceTexts{use: "skip"}, func(context.Context, *mqueue.Manager, string, mqueue.DeadLetterFilter) ([]mqueue.DeadLetterProgress, error) {
			return []mqueue.DeadLetterProgress{{Count: 1, Position: "0"}}, want
		}, func(*mqueue.Manager, string, int) string { return "skipped" })
		cmd.SetArgs([]string{"order_mail", "--all"})
		cmd.SetOut(failedProgressWriter{})
		err := cmd.ExecuteContext(t.Context())
		require.ErrorIs(t, err, want)
		require.ErrorIs(t, err, errQueueTest)
	})
}
