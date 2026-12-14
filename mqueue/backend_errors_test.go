package mqueue

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type faultConn struct {
	*fakeConn
	fault string
	err   error
	rows  []Record
}

func (c *faultConn) Topics(ctx context.Context, n []string) ([]TopicStatus, error) {
	if c.fault == "topics" {
		return nil, c.err
	}
	return c.fakeConn.Topics(ctx, n)
}
func (c *faultConn) CreateTopics(context.Context, []TopicSpec) error { return c.err }
func (c *faultConn) Lag(context.Context, string, []string) ([]PartitionLag, error) {
	if c.fault == "lag" {
		return nil, c.err
	}
	return []PartitionLag{{Partition: 0, Lag: 1}}, nil
}
func (c *faultConn) Read(context.Context, string, int, string, int) ([]Record, error) {
	if c.fault == "read" {
		return nil, c.err
	}
	return c.rows, nil
}
func (c *faultConn) CommitOffset(context.Context, string, string, int, string) error { return c.err }
func (c *faultConn) Close() error                                                    { return c.err }

func TestBackendErrors(t *testing.T) {
	ctx := t.Context()
	const name = "send_email"
	m, c, w := fakeManager(t, func(context.Context, Message) error { return nil }, true)
	bad := &faultConn{fakeConn: c, err: errors.New("backend unavailable")}
	m.conns["default"] = bad
	defer func() { m.conns["default"] = c }()
	bad.fault = "topics"
	_, err := m.Topics(ctx)
	require.ErrorIs(t, err, bad.err)
	require.ErrorIs(t, m.CreateTopics(ctx), bad.err)
	_, err = m.CreateTopic(ctx, "default", TopicSpec{Name: "payments", Partitions: 1})
	require.ErrorIs(t, err, bad.err, "describe the topic")
	require.ErrorIs(t, m.closeAll(), bad.err)
	bad.fault = "lag"
	_, err = m.CreateTopic(ctx, "default", TopicSpec{Name: "payments", Partitions: 1})
	require.ErrorIs(t, err, bad.err, "create the topic")
	_, err = m.Lag(ctx, name)
	require.ErrorIs(t, err, bad.err)
	_, err = m.SkipDeadLetters(ctx, name, DeadLetterFilter{})
	require.ErrorIs(t, err, bad.err)
	bad.fault = "read"
	_, err = m.DeadLetter(ctx, name, 0, "0")
	require.ErrorIs(t, err, bad.err)
	_, err = m.SkipDeadLetters(ctx, name, DeadLetterFilter{})
	require.ErrorIs(t, err, bad.err)
	bad.fault = ""
	progress, err := m.SkipDeadLetters(ctx, name, DeadLetterFilter{})
	require.NoError(t, err)
	require.Empty(t, progress)
	bad.rows = []Record{{Position: "0"}}
	_, err = m.SkipDeadLetters(ctx, name, DeadLetterFilter{})
	require.ErrorIs(t, err, bad.err)
	_, err = m.DeadLetter(ctx, "missing", 0, "0")
	require.ErrorIs(t, err, ErrConsumerNotFound)
	_, err = m.SkipDeadLetters(ctx, "missing", DeadLetterFilter{})
	require.ErrorIs(t, err, ErrConsumerNotFound)
	_, err = m.ReplayDeadLetters(ctx, "missing", DeadLetterFilter{})
	require.ErrorIs(t, err, ErrConsumerNotFound)
	w.e.s.retry = []RetryConfig{{Topic: "orders"}}
	delete(c.partitions, "orders")
	_, err = m.ReplayDeadLetters(ctx, name, DeadLetterFilter{})
	require.ErrorIs(t, err, ErrTopicMismatch)
}

func TestWorkerCancellationDuringRetry(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	calls := 0
	_, c, w := fakeManager(t, func(context.Context, Message) error { calls++; return errors.New("failed") }, true)
	w.e.s.retry = []RetryConfig{{Topic: "dlq", Delay: time.Hour}}
	r := record()
	r.Time = time.Now()
	require.False(t, w.handle(ctx, 0, r))
	require.Zero(t, calls)
	w.e.s.attempts = 2
	w.e.s.backoff = time.Hour
	require.False(t, w.handle(ctx, -1, r))
	require.Equal(t, 1, calls)
	w.e.s.attempts = 1
	c.fails = -1
	require.False(t, w.handle(ctx, -1, r))
	require.Empty(t, c.records())
}

func TestDriverRegistryContract(t *testing.T) {
	require.Panics(t, func() { Register("invalid", nil) })
	require.Panics(t, func() { Register(fakeDriver, func(DriverConfig) (Conn, error) { return nil, nil }) })
	names := Drivers()
	require.Contains(t, names, fakeDriver)
	require.True(t, slices.IsSorted(names))
	require.Error(t, DecodeOptions(map[string]any{}, 42))
	m, err := New(Config{}, Env{}, nil)
	require.NoError(t, err)
	require.NoError(t, m.Run(t.Context()))
	require.NoError(t, m.Close())
}

func TestPartialAdvanceLogsError(t *testing.T) {
	var out bytes.Buffer
	m := &Manager{logger: slog.New(slog.NewJSONHandler(&out, nil))}
	m.logAdvance(t.Context(), "skip", "orders", []DeadLetterProgress{{Partition: 1, Count: 2, Position: "5"}}, errors.New("cursor failed"))
	require.Contains(t, out.String(), `"level":"ERROR"`)
	require.Contains(t, out.String(), "cursor failed")
	require.Contains(t, out.String(), `"position":"5"`)
}
