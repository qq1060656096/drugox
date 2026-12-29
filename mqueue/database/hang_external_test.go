//go:build integration

package database

import (
	"context"
	"io"
	"log/slog"
	"net"
	"regexp"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// silentProxy 是测试进程和数据库之间的转发器，可以让连接不应答：连接还在，发过去的数据被吞掉，也不出错。
type silentProxy struct {
	mu     sync.Mutex
	conns  []*atomic.Bool // 已有的连接，值为 true 时不应答
	silent bool           // 新的连接也不应答
}

// hostPort 匹配 DSN 里的地址，前面是 @（PostgreSQL、SQL Server）、左括号（MySQL）或引号（Oracle）。
var hostPort = regexp.MustCompile(`([@("])([\w.-]+:\d+)`)

// proxied 启动一个转发到 dsn 里那个地址的 silentProxy，测试结束时停止，返回连接它的 DSN。
func proxied(t *testing.T, dsn string) (string, *silentProxy) {
	t.Helper()
	m := hostPort.FindStringSubmatchIndex(dsn)
	require.NotNil(t, m, "no address in the dsn")
	target := dsn[m[4]:m[5]]
	l, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	p := &silentProxy{}
	var open []net.Conn // 受 p.mu 保护
	t.Cleanup(func() {
		_ = l.Close()
		p.mu.Lock()
		defer p.mu.Unlock()
		for _, c := range open {
			_ = c.Close()
		}
	})
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			server, err := net.Dial("tcp", target)
			if err != nil {
				_ = client.Close()
				continue
			}
			silent := new(atomic.Bool)
			p.mu.Lock()
			silent.Store(p.silent)
			p.conns = append(p.conns, silent)
			open = append(open, client, server)
			p.mu.Unlock()
			for _, c := range [][2]net.Conn{{server, client}, {client, server}} {
				go func() {
					defer func() { _ = c[0].Close() }()
					_, _ = io.Copy(writerFunc(func(b []byte) (int, error) {
						if silent.Load() {
							return len(b), nil
						}
						return c[0].Write(b)
					}), c[1])
				}()
			}
		}
	}()
	return dsn[:m[4]] + l.Addr().String() + dsn[m[5]:], p
}

// writerFunc 是只有 Write 的 io.Writer。
type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// hang 让已有的连接不再应答，all 为 true 时以后的新连接也不应答。
func (p *silentProxy) hang(all bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.silent = all
	for _, c := range p.conns {
		c.Store(true)
	}
}

// recover 让以后的新连接正常应答；已经不应答的连接还是不应答。
func (p *silentProxy) recover() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.silent = false
}

// TestSilentConnections 检查数据库的连接还在、但不再应答时，消费者记日志、换连接，恢复消费。
func TestSilentConnections(t *testing.T) {
	eachDB(t, func(t *testing.T, db testDB) {
		if db.name == "sqlite" {
			t.Skip("no network")
		}
		dsn := db.newDSN(t)
		direct := connOn(t, db.openEnv(t, dsn, true), map[string]int{"orders": 3}, 0) // 直连，发消息、查结果
		pdsn, proxy := proxied(t, dsn)
		c, err := open(db.openEnv(t, pdsn, false), direct.topics...)
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, c.Close()) })
		logs := &logRecorder{}
		c.logger = slog.New(logs)

		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan error, 1)
		go func() {
			stopped <- c.Consume(ctx, mqueue.ConsumeOptions{
				GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest, SessionTimeout: 6 * time.Second,
			}, func(ctx context.Context, cl mqueue.Claim) error {
				for {
					r, err := cl.Next(ctx)
					if err != nil {
						return nil
					}
					for cl.Commit(ctx, r.Offset+1) != nil && ctx.Err() == nil {
						time.Sleep(100 * time.Millisecond)
					}
				}
			})
		}()
		sent := 0
		send := func() {
			require.NoError(t, direct.Send(t.Context(), "default", recordsOf("orders", "", 3)))
			sent += 3
		}
		handled := func(d time.Duration) {
			t.Helper()
			start := time.Now()
			require.Eventually(t, func() bool {
				return count(t, direct, "SELECT COALESCE(SUM(next_offset), 0) FROM mqueue_offsets WHERE group_id = 'g'") == int64(sent)
			}, d, 50*time.Millisecond, "the messages are not handled, logs:\n%s", logs.text())
			t.Logf("handled after %s", time.Since(start).Round(100*time.Millisecond))
		}
		send()
		handled(20 * time.Second)

		proxy.hang(false) // 已有的连接不应答，新的正常
		send()
		handled(40 * time.Second)
		assert.Contains(t, logs.text(), "no response from the database within")

		proxy.hang(true) // 新的连接也不应答，比 session_timeout 还久
		time.Sleep(15 * time.Second)
		assert.Contains(t, logs.text(), "WARN consumer group heartbeat failed")
		proxy.recover()
		send()
		handled(40 * time.Second)

		cancel()
		require.NoError(t, <-stopped)
	})
}
