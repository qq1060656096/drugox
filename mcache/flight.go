package mcache

import (
	"context"
	"fmt"
	"runtime/debug"
	"sync"
)

// group 合并 key 相同的并发调用：同一时刻每个 key 只执行一次 fn，其他调用等它的结果。零值可用。
//
// 只实现了 Remember 需要的部分，所以没有引入 golang.org/x/sync/singleflight。
type group struct {
	mu    sync.Mutex
	calls map[string]*call // key → 正在执行的调用
}

// call 是一次 fn 调用，done 关闭后 val、err 才可以读。
type call struct {
	done chan struct{}
	val  []byte
	err  error
}

// do 返回 fn 的结果；key 相同的调用正在执行时不再执行 fn，等它的结果。
//
// fn 在单独的 goroutine 里执行，调用方按自己的 ctx 等待：ctx 先结束时返回 ctx.Err()，
// fn 继续执行，结果交给其他还在等的调用方。fn panic 时转成错误返回给所有调用方，不让进程崩溃。
func (g *group) do(ctx context.Context, key string, fn func() ([]byte, error)) ([]byte, error) {
	g.mu.Lock()
	c, ok := g.calls[key]
	if !ok {
		if g.calls == nil {
			g.calls = make(map[string]*call)
		}
		c = &call{done: make(chan struct{})}
		g.calls[key] = c
		go g.run(key, c, fn)
	}
	g.mu.Unlock()

	select {
	case <-c.done:
		return c.val, c.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// run 执行 fn 并记录结果，然后把 c 从 g 里移除，再通知等待的调用方。
// 先移除再通知，之后的调用会重新执行 fn，不会拿到这次的结果。
func (g *group) run(key string, c *call, fn func() ([]byte, error)) {
	defer func() {
		if r := recover(); r != nil {
			c.val, c.err = nil, fmt.Errorf("mcache: remember %q panicked: %v\n%s", key, r, debug.Stack())
		}
		g.mu.Lock()
		delete(g.calls, key)
		g.mu.Unlock()
		close(c.done)
	}()
	c.val, c.err = fn()
}
