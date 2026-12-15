package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb/bizdbtest"
	bookbiz "github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	bookdata "github.com/qq1060656096/drugox/templates/project/internal/module/book/data"
	lendingbiz "github.com/qq1060656096/drugox/templates/project/internal/module/lending/biz"
	lendingdata "github.com/qq1060656096/drugox/templates/project/internal/module/lending/data"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/event"
)

// fakeProducer 记下发送的消息，fail 为 true 时发送失败。
type fakeProducer struct {
	sent []mqueue.Message
	fail bool
}

func (p *fakeProducer) Send(_ context.Context, _ string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if p.fail {
		return nil, errors.New("queue down")
	}
	p.sent = append(p.sent, msgs...)
	return make([]mqueue.SendResult, len(msgs)), nil
}

// library 是一个测试的馆：一本只有一册的书、三位读者，第三位读者借走了这本书，前两位订阅了它。
type library struct {
	db       *bizdb.DB
	producer *fakeProducer
	notifier *Notifier
	lending  lendingbiz.Repo
	book     uint64
	readers  [3]uint64
	loan     uint64
}

// newLibrary 按示例 plus 的步骤准备数据。cfg 是 notice 的配置，failReturn 是 lending 的演练开关。
func newLibrary(t *testing.T, ctx context.Context, db *bizdb.DB, cfg Config, failReturn bool) *library {
	cache := bizdbtest.Cache(t)
	l := &library{db: db, producer: &fakeProducer{}}
	l.notifier = New(db, l.producer, "notice.available", cfg, nil)
	l.lending = lendingdata.NewRepo(db, cache, lendingdata.Options{Hooks: []event.Hook{l.notifier.Hook()}, FailReturn: failReturn})

	b := bookbiz.Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 1}
	require.NoError(t, bookdata.NewBookRepo(db, cache).Create(ctx, &b))
	l.book = b.ID
	for i := range l.readers {
		r := lendingbiz.Reader{Name: "Reader"}
		require.NoError(t, l.lending.CreateReader(ctx, &r))
		l.readers[i] = r.ID
	}
	loan, err := l.lending.Borrow(ctx, l.readers[2], l.book)
	require.NoError(t, err)
	l.loan = loan.ID
	for _, r := range l.readers[:2] {
		_, created, err := l.notifier.Subscribe(ctx, SubscribeInput{ReaderID: r, BookID: l.book})
		require.NoError(t, err)
		require.True(t, created)
	}
	_, created, err := l.notifier.Subscribe(ctx, SubscribeInput{ReaderID: l.readers[0], BookID: l.book})
	require.NoError(t, err)
	require.False(t, created, "subscribing again returns the waiting subscription")
	return l
}

// deliver 把发出的第 i 条消息作为第 attempt 次处理交给 Handle。
func (l *library) deliver(ctx context.Context, i, attempt int) error {
	return l.notifier.Handle(ctx, mqueue.TopicMessage{Message: l.producer.sent[i], Topic: "notice.available", Attempt: attempt})
}

// notified 返回每位读者收到的通知数。
func (l *library) notified(t *testing.T, ctx context.Context) [3]int {
	var counts [3]int
	for i, r := range l.readers {
		ns, err := l.notifier.Notifications(ctx, r)
		require.NoError(t, err)
		counts[i] = len(ns)
	}
	return counts
}

// TestNotifySubscribers 按 S4：还书使可借册数从 0 变成 1，两位订阅者各收到一条通知，没订阅的第三人没有；重复投递不重复通知。
func TestNotifySubscribers(t *testing.T) {
	_, db := bizdbtest.Open(t)
	ctx := bizdbtest.Context(t)
	l := newLibrary(t, ctx, db, Config{PublishAfterCommit: true}, false)

	_, err := l.lending.Return(ctx, l.loan)
	require.NoError(t, err)
	require.Len(t, l.producer.sent, 1, "the event is sent right after the commit")
	assert.Contains(t, l.producer.sent[0].Key, "book:")
	pending, err := l.notifier.Outbox(ctx)
	require.NoError(t, err)
	assert.Empty(t, pending)

	for range 3 {
		require.NoError(t, l.deliver(ctx, 0, 1))
	}
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
	subs, err := l.notifier.Subscriptions(ctx, l.book)
	require.NoError(t, err)
	for _, s := range subs {
		assert.Equal(t, "notified", s.Status)
	}

	// 书又被借走再还回：订阅已经结束，不再通知
	loan, err := l.lending.Borrow(ctx, l.readers[0], l.book)
	require.NoError(t, err)
	_, err = l.lending.Return(ctx, loan.ID)
	require.NoError(t, err)
	require.Len(t, l.producer.sent, 2)
	require.NoError(t, l.deliver(ctx, 1, 1))
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
}

// TestPartialFailure 检查部分读者发送失败时消息返回错误（队列重试），重试只补发失败的读者；
// 次数用完进死信后，改好配置重放（处理次数接着数）同样只补发失败的读者。
func TestPartialFailure(t *testing.T) {
	_, db := bizdbtest.Open(t)
	ctx := bizdbtest.Context(t)
	l := newLibrary(t, ctx, db, Config{PublishAfterCommit: true}, false)
	failing := l.readers[1]
	l.notifier.cfg.FailReaderIDs = []uint64{failing}
	l.notifier.cfg.FailAttempts = 2

	_, err := l.lending.Return(ctx, l.loan)
	require.NoError(t, err)
	require.Error(t, l.deliver(ctx, 0, 1))
	assert.Equal(t, [3]int{1, 0, 0}, l.notified(t, ctx), "the other reader is notified on the first attempt")
	require.Error(t, l.deliver(ctx, 0, 2))
	subs, err := l.notifier.Subscriptions(ctx, l.book)
	require.NoError(t, err)
	assert.Equal(t, [3]any{"waiting", 2, true}, [3]any{subs[1].Status, subs[1].Attempts, subs[1].LastError != ""})
	require.NoError(t, l.deliver(ctx, 0, 3), "the third attempt succeeds")
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))

	// 一直失败：重试次数用完后进死信；关掉演练开关后重放（处理次数是死信上记的加 1）
	_, db2 := bizdbtest.Open(t)
	l2 := newLibrary(t, ctx, db2, Config{PublishAfterCommit: true, FailReaderIDs: []uint64{failing}}, false)
	_, err = l2.lending.Return(ctx, l2.loan)
	require.NoError(t, err)
	for attempt := 1; attempt <= 3; attempt++ {
		require.Error(t, l2.deliver(ctx, 0, attempt))
	}
	assert.Equal(t, [3]int{1, 0, 0}, l2.notified(t, ctx))
	l2.notifier.cfg.FailReaderIDs = nil
	require.NoError(t, l2.deliver(ctx, 0, 4), "replaying the dead letter")
	require.NoError(t, l2.deliver(ctx, 0, 5), "replaying it twice")
	assert.Equal(t, [3]int{1, 1, 0}, l2.notified(t, ctx))
}

// TestOutbox 检查还书回滚时发件箱也回滚；不在提交后发送时事件留在发件箱，Flush 补发；队列故障时留在发件箱、记下原因。
func TestOutbox(t *testing.T) {
	ctx := bizdbtest.Context(t)

	_, db := bizdbtest.Open(t)
	l := newLibrary(t, ctx, db, Config{PublishAfterCommit: true}, true)
	_, err := l.lending.Return(ctx, l.loan)
	require.ErrorIs(t, err, lendingdata.ErrDrill)
	pending, err := l.notifier.Outbox(ctx)
	require.NoError(t, err)
	assert.Empty(t, pending, "the outbox rolls back with the return")
	assert.Empty(t, l.producer.sent)

	_, db = bizdbtest.Open(t)
	l = newLibrary(t, ctx, db, Config{}, false)
	l.producer.fail = true
	_, err = l.lending.Return(ctx, l.loan)
	require.NoError(t, err)
	_, err = l.notifier.Flush(ctx)
	require.Error(t, err)
	pending, err = l.notifier.Outbox(ctx)
	require.NoError(t, err)
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Attempts)
	assert.Equal(t, "return:1", pending[0].EventID)

	l.producer.fail = false
	sent, err := l.notifier.Flush(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, sent)
	pending, err = l.notifier.Outbox(ctx)
	require.NoError(t, err)
	assert.Empty(t, pending)
	require.NoError(t, l.deliver(ctx, 0, 1))
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
}

// TestInvalidMessage 检查内容不合法的消息直接进死信。
func TestInvalidMessage(t *testing.T) {
	_, db := bizdbtest.Open(t)
	n := New(db, &fakeProducer{}, "notice.available", Config{}, nil)
	err := n.Handle(bizdbtest.Context(t), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte("{}")}})
	assert.True(t, mqueue.IsPermanent(err))
}

// TestTenants 按 S5：两个馆的图书、读者、借阅记录 ID 都相同，两次通知都完成，key 带租户，
// 一个馆的去重不影响另一个馆；认不出的租户直接进死信。
func TestTenants(t *testing.T) {
	if !bizdb.MultiTenant {
		t.Skip("single-database project")
	}
	_, db := bizdbtest.Open(t)
	a, b := bizdbtest.WithTenant(t.Context(), "a"), bizdbtest.WithTenant(t.Context(), "b")
	la := newLibrary(t, a, db, Config{PublishAfterCommit: true}, false)
	lb := newLibrary(t, b, db, Config{PublishAfterCommit: true}, false)
	require.Equal(t, [2]uint64{la.loan, la.book}, [2]uint64{lb.loan, lb.book}, "the same local IDs")

	_, err := la.lending.Return(a, la.loan)
	require.NoError(t, err)
	_, err = lb.lending.Return(b, lb.loan)
	require.NoError(t, err)
	assert.Equal(t, "a:book:1", la.producer.sent[0].Key)
	assert.Equal(t, "b:book:1", lb.producer.sent[0].Key)
	require.NoError(t, la.deliver(a, 0, 1))
	require.NoError(t, lb.deliver(b, 0, 1))
	assert.Equal(t, [3]int{1, 1, 0}, la.notified(t, a))
	assert.Equal(t, [3]int{1, 1, 0}, lb.notified(t, b))

	err = la.deliver(bizdbtest.WithTenant(t.Context(), "zzz"), 0, 1)
	assert.True(t, mqueue.IsPermanent(err), "unknown tenant: %v", err)
}
