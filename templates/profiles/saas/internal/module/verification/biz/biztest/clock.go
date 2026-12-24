package biztest

import (
	"sync"
	"time"
)

// Clock 是能往前拨的时钟：不拨就一直停在同一个时刻。把 Now 交给 biz.WithClock。可以并发使用。
type Clock struct {
	mu  sync.Mutex
	now time.Time
}

// NewClock 返回停在 start 的时钟。
func NewClock(start time.Time) *Clock {
	return &Clock{now: start}
}

// Now 返回时钟现在的时刻。
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance 把时钟往前拨 d。
func (c *Clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}
