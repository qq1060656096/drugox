package database

import (
	"context"
	"database/sql"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
)

// hangingPool 包装连接池：包含 match 的语句像连接还在、数据库不应答那样，一直等到 ctx 结束，不出错也不返回。
// match 为 nil 时都正常，指向空字符串时所有语句都这样，包括开事务。
type hangingPool struct {
	*sql.DB
	match atomic.Pointer[string]
}

// hang 让包含 match 的语句不应答，match 为空时是所有语句。
func (p *hangingPool) hang(match string) { p.match.Store(&match) }

// recover 让之后的语句恢复正常，已经在等的还是等到 ctx 结束。
func (p *hangingPool) recover() { p.match.Store(nil) }

func (p *hangingPool) wait(ctx context.Context, query string) error {
	if m := p.match.Load(); m == nil || !strings.Contains(query, *m) {
		return nil
	}
	<-ctx.Done()
	return ctx.Err()
}

func (p *hangingPool) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	if err := p.wait(ctx, query); err != nil {
		return nil, err
	}
	return p.DB.ExecContext(ctx, query, args...)
}

func (p *hangingPool) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	if err := p.wait(ctx, query); err != nil {
		return nil, err
	}
	return p.DB.QueryContext(ctx, query, args...)
}

func (p *hangingPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	if err := p.wait(ctx, "BEGIN"); err != nil {
		return nil, err
	}
	return p.DB.BeginTx(ctx, opts)
}

// hangable 把 c 用的连接池换成 hangingPool，一次操作最多等 100 毫秒。
func hangable(t *testing.T, c *conn) *hangingPool {
	t.Helper()
	pool, err := c.db.DB()
	require.NoError(t, err)
	p := &hangingPool{DB: pool}
	c.db = c.db.Session(&gorm.Session{Context: context.Background()})
	c.db.Statement.ConnPool = p
	c.timeout = 100 * time.Millisecond
	t.Cleanup(p.recover)
	return p
}

// logRecorder 是记下日志文字的 slog.Handler。
type logRecorder struct {
	slog.Handler
	mu   sync.Mutex
	msgs []string
}

func (r *logRecorder) Enabled(context.Context, slog.Level) bool { return true }

func (r *logRecorder) WithAttrs([]slog.Attr) slog.Handler { return r }

// Handle 同 mlog，把 ctx 里的字段也写进这一条。
func (r *logRecorder) Handle(ctx context.Context, rec slog.Record) error {
	var b strings.Builder
	b.WriteString(rec.Level.String() + " " + rec.Message)
	rec.AddAttrs(mlog.AttrsFromContext(ctx)...)
	rec.Attrs(func(a slog.Attr) bool {
		b.WriteString(" " + a.String())
		return true
	})
	r.mu.Lock()
	defer r.mu.Unlock()
	r.msgs = append(r.msgs, b.String())
	return nil
}

// text 返回记下的全部日志，一条一行。
func (r *logRecorder) text() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.msgs, "\n")
}

// TestDatabaseNotResponding 检查连接还在、数据库不应答时消费者不会一直卡住：记 warn 日志，过了 session_timeout
// 停止处理分区；数据库恢复后重新拿到分区，接着处理。
func TestDatabaseNotResponding(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	logs := &logRecorder{}
	c.logger = slog.New(logs)
	pool := hangable(t, c)
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 3)))

	type event struct {
		claim mqueue.Claim
		done  bool
	}
	events := make(chan event, 16)
	ctx, cancel := context.WithCancel(t.Context())
	stopped := make(chan error, 1)
	go func() {
		stopped <- c.Consume(ctx, mqueue.ConsumeOptions{
			GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest, SessionTimeout: 600 * time.Millisecond,
		}, func(ctx context.Context, cl mqueue.Claim) error {
			events <- event{claim: cl}
			for { // 像 mqueue 那样一直取消息、提交，直到 ctx 结束
				r, err := cl.Next(ctx)
				if err != nil {
					break
				}
				_ = cl.Commit(ctx, r.Offset+1)
			}
			events <- event{claim: cl, done: true}
			return nil
		})
	}()
	next := func(msg string) event {
		t.Helper()
		select {
		case e := <-events:
			return e
		case <-time.After(10 * time.Second):
			require.FailNow(t, msg, "logs:\n%s", logs.text())
			return event{}
		}
	}
	require.False(t, next("the partition is not claimed").done)
	require.Eventually(t, func() bool {
		return count(t, c, "SELECT COUNT(*) FROM mqueue_offsets WHERE group_id = 'g' AND next_offset = 3") == 1
	}, 5*time.Second, 10*time.Millisecond)

	pool.hang("")
	require.True(t, next("the partition is still being handled after session_timeout").done)
	assert.Contains(t, logs.text(), "WARN poll partitions failed error=[msg=no response from the database within 100ms")
	assert.Contains(t, logs.text(), "WARN consumer group heartbeat failed error=[msg=no response from the database within 100ms")

	pool.recover()
	require.False(t, next("the partition is not claimed again after the database recovered").done)
	require.NoError(t, c.Send(t.Context(), "default", recordsOf("orders", "", 1)))
	require.Eventually(t, func() bool {
		return count(t, c, "SELECT COUNT(*) FROM mqueue_offsets WHERE group_id = 'g' AND next_offset = 4") == 1
	}, 5*time.Second, 10*time.Millisecond)
	cancel()
	require.NoError(t, <-stopped)
}

// TestCommitNotResponding 检查数据库不应答时提交位置也会返回错误：开事务不跟着 ctx 取消，单独限制了时间。
func TestCommitNotResponding(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	pool := hangable(t, c)
	claims, stop := consume(t, c, "g", 3*time.Second)
	cl := nextClaim(t, claims)

	pool.hang("")
	done := make(chan error, 1)
	go func() { done <- cl.Commit(context.Background(), 1) }()
	select {
	case err := <-done:
		assert.ErrorContains(t, err, "no response from the database within 100ms")
	case <-time.After(10 * time.Second):
		require.FailNow(t, "commit did not return")
	}
	pool.recover()
	require.NoError(t, cl.Commit(t.Context(), 1))
	require.NoError(t, stop())
}

// TestReleaseNotResponding 检查交出分区时数据库不应答、没能释放锁，恢复后会补上：锁不能随着续期一直留在原来的成员手里。
func TestReleaseNotResponding(t *testing.T) {
	env := testDBs[0].newEnv(t, true)
	c := connOn(t, env, map[string]int{"orders": 2}, 0)
	pool := hangable(t, c)
	claims, stop := consume(t, c, "g", 900*time.Millisecond)
	nextClaim(t, claims)
	nextClaim(t, claims)

	pool.hang("DELETE FROM mqueue_claims WHERE group_id = ? AND topic = ? AND part = ? AND member_id = ?")
	other := connOn(t, env, map[string]int{"orders": 2}, 0)
	claims2, stop2 := consume(t, other, "g", 900*time.Millisecond)
	noClaim(t, claims2, 1500*time.Millisecond, "the lock is not released yet")
	pool.recover()
	assert.Equal(t, 1, nextClaim(t, claims2).Partition())
	require.NoError(t, stop2())
	require.NoError(t, stop())
}
