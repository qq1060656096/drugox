package iauth

import (
	"context"
	"sync"
	"time"
)

// 只有能读到进程 CPU 时间且计算名额较多时，才在共享名额前调节登录并发。
// 不能先占共享名额再排队，否则登录会挡住注册和创建员工。
var loginChecks *loginGate

const (
	loginSamplePeriod = 100 * time.Millisecond
	minLoginChecks    = 4
)

// loginGate 的通道只存空闲名额，等待方可直接取消。缩容只在归还时回收名额，
// 已经开始的校验照常执行。采样和扩缩容都由归还方完成，不需要后台任务。
type loginGate struct {
	free    chan struct{}
	readCPU func() (time.Duration, bool)

	mu     sync.Mutex
	limit  int // 已发出和空闲名额之和
	target int
	since  time.Time
	cpu    time.Duration
}

func newLoginGate(n int, readCPU func() (time.Duration, bool)) *loginGate {
	if n <= minLoginChecks {
		return nil
	}
	g := &loginGate{free: make(chan struct{}, n), readCPU: readCPU, limit: n, target: n}
	for range n {
		g.free <- struct{}{}
	}
	return g
}

func (g *loginGate) acquire(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-g.free:
		return nil
	}
}

func (g *loginGate) release() {
	g.mu.Lock()
	defer g.mu.Unlock()

	free := len(g.free)
	switch {
	case free == g.limit-1:
		// 这一批已结束，下一批从启动上限开始，避免沿用上一次的负载。
		g.since = time.Time{}
		g.target = cap(g.free)
	case free > 0:
		// 允许交接时短暂空出少量名额。空出四分之一时中断采样，避免把轻载当作争用。
		if free*4 >= g.limit {
			g.since = time.Time{}
		}
	case g.limit == g.target:
		g.sample(time.Now())
	}

	g.limit--
	for g.limit < g.target {
		g.limit++
		g.free <- struct{}{}
	}
}

// sample 只比较满载期间进程得到的 CPU 时间和经过的时间。不到一半的并发
// 能同时运行时，按实得核数向上取整，减少工作内存争用。接近用满时逐步恢复。
// 进程中其他任务的用量也包含在内，此时宁可多保留名额。
func (g *loginGate) sample(now time.Time) {
	elapsed := now.Sub(g.since)
	if !g.since.IsZero() && elapsed < loginSamplePeriod {
		return
	}
	cpu, ok := g.readCPU()
	if !ok {
		g.since = time.Time{}
		g.target = cap(g.free)
		return
	}
	if !g.since.IsZero() && cpu > g.cpu {
		used := cpu - g.cpu
		full := elapsed * time.Duration(g.limit)
		switch {
		case used*2 < full:
			g.target = max(minLoginChecks, int((used+elapsed-1)/elapsed))
		case used*10 >= full*9:
			g.target = min(cap(g.free), g.limit+g.limit/4)
		}
	}
	g.since, g.cpu = now, cpu
}
