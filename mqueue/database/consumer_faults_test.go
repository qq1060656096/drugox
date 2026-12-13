package database

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mqueue"
)

// logProbe 在队列报告指定的状态后再停止，避免按时间猜测后台协程的进度。
type logProbe struct {
	slog.Handler
	observe func(string)
}

func (p logProbe) Enabled(context.Context, slog.Level) bool      { return true }
func (p logProbe) Handle(_ context.Context, r slog.Record) error { p.observe(r.Message); return nil }

func TestConsumeReportsJoinAndHandlerFailures(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	require.EqualError(t, c.Consume(ctx, mqueue.ConsumeOptions{}, nil), "no topics to consume")
	opts := mqueue.ConsumeOptions{Group: "group", Topics: []string{"orders"}, SessionTimeout: time.Second}
	stopped, stop := context.WithCancel(ctx)
	stop()
	require.NoError(t, c.Consume(stopped, opts, nil))
	require.ErrorIs(t, c.Consume(ctx, opts, func(context.Context, mqueue.Claim) error { return errSQLFault }), errSQLFault)
	require.NoError(t, c.db.Exec("DROP TABLE mqueue_members").Error)
	require.ErrorContains(t, c.Consume(ctx, opts, nil), "join consumer group group")
}

func TestPartitionStorageFaults(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, diagnostic string
		next, cancelQuery        bool
	}{{"lock failure", "DELETE FROM mqueue_claims", "claim partition failed", false, false}, {"offset query failure", "SELECT next_seq FROM mqueue_offsets", "read committed position failed", false, false}, {"fetch failure", "SELECT seq, msg_key", "fetch records failed", true, false}, {"cancel while fetching", "SELECT seq, msg_key", "", true, true}} {
		t.Run(tc.name, func(t *testing.T) {
			c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			tp := topicPartition{"orders", 0}
			m := &member{c: c, group: "g", id: "member", session: time.Minute, heartbeat: time.Hour}
			hit := false
			c.logger = slog.New(logProbe{Handler: slog.DiscardHandler, observe: func(msg string) {
				if tc.diagnostic != "" && msg == tc.diagnostic {
					hit = true
					cancel()
				}
			}})
			interceptSQL(t, c.db, func(q string, tx *gorm.DB) {
				if strings.HasPrefix(q, tc.prefix) {
					tx.AddError(errSQLFault)
					if tc.cancelQuery {
						hit = true
						cancel()
					}
				}
			})
			if tc.next {
				cl := &claim{m: m, tp: tp}
				_, err := cl.Next(ctx)
				require.ErrorIs(t, err, context.Canceled)
			} else {
				r := &partitionRun{cancel: cancel, done: make(chan struct{})}
				m.runPartition(ctx, tp, r)
				select {
				case <-r.done:
				default:
					t.Fatal("partition did not stop")
				}
			}
			require.True(t, hit)
			require.ErrorIs(t, ctx.Err(), context.Canceled)
		})
	}
}

func TestRebalanceRevokesOwnedPartition(t *testing.T) {
	c := newConn(t, testDBs[0], nil, 0)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r := &partitionRun{cancel: cancel, done: make(chan struct{})}
	m := &member{c: c, owned: map[topicPartition]*partitionRun{{"orders", 0}: r}}
	m.rebalance(t.Context(), nil)
	require.True(t, r.stopping)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
}

func TestWatcherRecoveryAndCleanup(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, time.Hour)
	changed, err := c.watch.poll(t.Context(), nil, nil)
	require.NoError(t, err)
	require.False(t, changed)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c.opts.PollInterval = time.Hour
	c.opts.CleanupInterval = time.Millisecond
	polls := 0
	failCleanup := true
	interceptSQL(t, c.db, func(q string, tx *gorm.DB) {
		switch {
		case strings.HasPrefix(q, "SELECT MIN(seq)") && failCleanup:
			tx.AddError(errSQLFault)
		case strings.HasPrefix(q, "SELECT topic, part, next_seq"):
			polls++
			if polls == 1 {
				tx.AddError(errSQLFault)
			}
		}
	})
	var messages []string
	c.logger = slog.New(logProbe{Handler: slog.DiscardHandler, observe: func(msg string) {
		messages = append(messages, msg)
		if msg == "poll partitions recovered" {
			cancel()
		}
	}})
	done := make(chan struct{})
	c.watch.loop(ctx, done)
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Equal(t, []string{"delete expired messages failed", "poll partitions failed", "delete expired messages failed", "poll partitions recovered"}, messages)
	failCleanup = false
	c.cleanup(ctx)
	n, err := c.deleteExpired(t.Context(), topicPartition{"orders", 0}, time.Now().UnixNano())
	require.NoError(t, err)
	require.Zero(t, n)
}
