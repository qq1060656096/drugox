package mqueuetest

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestMemoryConformance(t *testing.T) {
	Run(t, Backend{Driver: MemoryDriver, Options: func(t *testing.T) map[string]any { return map[string]any{"store": t.Name() + randomHex(t, 4)} }, Env: func(*testing.T) mqueue.Env { return mqueue.Env{} }})
}

func TestMemoryInvalidRequests(t *testing.T) {
	_, err := openMemory(mqueue.DriverConfig{Options: map[string]any{"store": []int{1}}})
	require.Error(t, err)
	_, err = openMemory(mqueue.DriverConfig{})
	require.ErrorContains(t, err, "store is required")
	c, err := openMemory(mqueue.DriverConfig{Options: map[string]any{"store": t.Name() + randomHex(t, 4)}})
	require.NoError(t, err)
	ctx := t.Context()
	require.NoError(t, c.CreateTopics(ctx, []mqueue.TopicSpec{{Name: "orders", Partitions: 1}}))
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	require.ErrorIs(t, c.Publish(cancelled, nil), context.Canceled)
	for _, r := range []mqueue.Record{{Topic: "missing"}, {Topic: "orders", Partition: 1}} {
		require.Error(t, c.Publish(ctx, []mqueue.Record{{Topic: "orders"}, r}))
		_, err = c.Read(ctx, r.Topic, r.Partition, "", 1)
		require.Error(t, err)
		require.Error(t, c.CommitOffset(ctx, "group", r.Topic, r.Partition, "0"))
	}
	rows, err := c.Read(ctx, "orders", 0, "", 10)
	require.NoError(t, err)
	require.Empty(t, rows)
	_, err = c.Read(ctx, "orders", 0, "bad", 1)
	require.Error(t, err)
	require.Error(t, c.CommitOffset(ctx, "group", "orders", 0, "-1"))
	want := errors.New("claim failed")
	err = c.Consume(ctx, mqueue.ConsumeOptions{Group: "group", Topics: []string{"orders"}}, func(ctx context.Context, claim mqueue.Claim) error {
		assert.Error(t, claim.Commit(ctx, "bad"))
		_, err := claim.Next(cancelled)
		assert.ErrorIs(t, err, context.Canceled)
		return want
	})
	require.ErrorIs(t, err, want)
}

func TestMemoryContendedPartition(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := openMemory(mqueue.DriverConfig{Options: map[string]any{"store": randomHex(t, 8)}})
		require.NoError(t, err)
		s := c.(*memConn).s
		gp := groupPartition{group: "group", topicPartition: topicPartition{topic: "orders"}}
		require.True(t, s.acquire(t.Context(), gp))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan bool, 1)
		go func() { done <- s.acquire(ctx, gp) }()
		synctest.Wait()
		cancel()
		require.False(t, <-done)
		go func() { done <- s.acquire(t.Context(), gp) }()
		synctest.Wait()
		s.release(gp)
		require.True(t, <-done)
		s.release(gp)
	})
}

// fatalRecorder 把预期的致命诊断转成可断言的消息，不中止整个测试。
type fatalRecorder struct{ testing.TB }

func (f fatalRecorder) Fatalf(format string, args ...any) { panic(fmt.Sprintf(format, args...)) }
func TestSuiteTimeoutDiagnostics(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		tb := fatalRecorder{t}
		require.EqualError(t, waitForStop(make(chan error), time.Second), "run did not return after cancel")
		require.PanicsWithValue(t, "timed out after 1s waiting to receive", func() { waitFor(tb, time.Second, "receive", func() bool { return false }) })
		f := newFixture(t, Backend{Driver: MemoryDriver, Options: func(*testing.T) map[string]any { return map[string]any{"store": randomHex(t, 8)} }})
		f.t = tb
		m := f.manager(f.config(map[string]int{"empty": 1}, nil))
		f.createTopics(m)
		require.PanicsWithValue(t, "no record in topic "+f.name("empty"), func() { f.readFirst(m, f.name("empty"), "reader") })
	})
}
func TestConsumeCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c, err := openMemory(mqueue.DriverConfig{Options: map[string]any{"store": randomHex(t, 8)}})
		require.NoError(t, err)
		require.NoError(t, c.CreateTopics(t.Context(), []mqueue.TopicSpec{{Name: "orders", Partitions: 1}}))
		s := c.(*memConn).s
		gp := groupPartition{group: "g", topicPartition: topicPartition{topic: "orders"}}
		opts := mqueue.ConsumeOptions{Group: "g", Topics: []string{"orders"}}
		require.True(t, s.acquire(t.Context(), gp))
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() {
			done <- c.Consume(ctx, opts, func(context.Context, mqueue.Claim) error { return errors.New("unexpected claim") })
		}()
		synctest.Wait()
		cancel()
		require.NoError(t, <-done)
		s.release(gp)
		ctx, cancel = context.WithCancel(t.Context())
		entered := make(chan struct{})
		release := make(chan struct{})
		want := errors.New("final claim error")
		go func() {
			done <- c.Consume(ctx, opts, func(context.Context, mqueue.Claim) error { close(entered); <-release; return want })
		}()
		<-entered
		cancel()
		synctest.Wait()
		close(release)
		require.ErrorIs(t, <-done, want)
	})
}
