// Package biztest 提供 biz.EventQueue 的内存实现，给 biz、service、entry 的单元测试用，不要在正式代码里引用。
// 真正发送到 Kafka 由 data 包的单元测试（假的 topic）和 cmd/app 的集成测试覆盖。
package biztest

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
)

// ErrQueue 是 Queue 在 Fail 为 true 时返回的错误，模拟队列故障。
var ErrQueue = errors.New("queue unavailable")

// Queue 是内存里的 biz.EventQueue，记下发送的事件，可以并发使用。
type Queue struct {
	// Fail 为 true 时 Publish 返回 ErrQueue，不记录事件。
	Fail bool

	mu     sync.Mutex
	events []biz.Event
}

var _ biz.EventQueue = (*Queue)(nil)

// Publish 记下 ev，返回分区 0、位置是从 0 开始的序号。
func (q *Queue) Publish(_ context.Context, ev biz.Event) (biz.Receipt, error) {
	if q.Fail {
		return biz.Receipt{}, ErrQueue
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.events = append(q.events, ev)
	return biz.Receipt{Partition: 0, Position: strconv.Itoa(len(q.events) - 1)}, nil
}

// Events 返回发送过的事件，按发送的顺序。
func (q *Queue) Events() []biz.Event {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]biz.Event(nil), q.events...)
}
