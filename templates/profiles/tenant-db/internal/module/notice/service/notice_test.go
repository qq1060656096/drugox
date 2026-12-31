package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb/idbtest"
	bookbiz "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/biz"
	bookdata "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/data"
	lendingbiz "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/biz"
	lendingdata "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/data"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/event"
	lendingservice "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/service"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/data"
)

// fakeProducer 记下发送的消息，fail 为 true、ctx 已经结束时发送失败。before 不为空时在发送前调用。
type fakeProducer struct {
	mu     sync.Mutex
	sent   []mqueue.Message
	fail   bool
	before func()
}

func (p *fakeProducer) Send(ctx context.Context, _ string, msgs ...mqueue.Message) ([]mqueue.SendResult, error) {
	if p.before != nil {
		p.before()
	}
	if p.fail {
		return nil, errors.New("queue down")
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sent = append(p.sent, msgs...)
	return make([]mqueue.SendResult, len(msgs)), nil
}

// newNoticeService 按 data → biz → service 组装 NoticeService，和模块的 newNoticeService 一样。
func newNoticeService(p Producer, cfg Config) (*NoticeService, biz.NoticeRepo) {
	repo := data.NewNoticeRepo()
	return NewNoticeService(biz.NewNoticeUsecase(repo, cfg.Drill(), nil), p, "notice.available", cfg, nil, data.Tenancy), repo
}

// library 是一个测试的馆：一本只有一册的书、三位读者，第三位读者借走了这本书，前两位订阅了它。
type library struct {
	producer *fakeProducer
	svc      *NoticeService
	repo     biz.NoticeRepo
	lending  *lendingservice.LendingService
	book     uint64
	readers  [3]uint64
	loan     uint64
}

// newLibrary 为可借提醒准备数据。cfg 是 notice 的配置，failReturn 是 lending 的演练开关。
func newLibrary(t *testing.T, ctx context.Context, cfg Config, failReturn bool) *library {
	l := &library{producer: &fakeProducer{}}
	l.svc, l.repo = newNoticeService(l.producer, cfg)
	opts := lendingservice.Options{Hooks: []event.Hook{l.svc.ReturnHook()}, FailReturn: failReturn}
	l.lending = lendingservice.NewLendingService(lendingbiz.NewLendingUsecase(lendingdata.NewLendingRepo()), opts, lendingdata.Tenancy)

	// 书用工厂 bookbiz.NewBook 造：新书全部可借
	nb, err := bookbiz.NewBook(ctx, bookbiz.RegisterBookParams{ISBN: "9780132350884", Title: "Clean Code", Copies: 1})
	require.NoError(t, err)
	b, err := bookdata.NewBookRepo().Save(ctx, nb)
	require.NoError(t, err)
	l.book = b.ID
	for i := range l.readers {
		r, err := l.lending.CreateReader(ctx, &lendingservice.CreateReaderInput{Name: "Reader"})
		require.NoError(t, err)
		l.readers[i] = r.ID
	}
	loan, err := l.lending.BorrowBook(ctx, &lendingservice.BorrowBookInput{ReaderID: l.readers[2], BookID: l.book})
	require.NoError(t, err)
	l.loan = loan.ID
	for _, r := range l.readers[:2] {
		out, err := l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: r, BookID: l.book})
		require.NoError(t, err)
		require.True(t, out.Created)
	}
	out, err := l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: l.readers[0], BookID: l.book})
	require.NoError(t, err)
	require.False(t, out.Created, "subscribing again returns the waiting subscription")
	return l
}

// setDrill 换掉演练开关：用同一个仓储重建 NoticeUsecase，还书钩子和消费者都用新的。
func (l *library) setDrill(d biz.Drill) {
	l.svc.uc = biz.NewNoticeUsecase(l.repo, d, nil)
}

// deliver 像消费者一样把发出的第 i 条消息解码，作为第 attempt 次处理交给 HandleBookAvailable。
func (l *library) deliver(ctx context.Context, i, attempt int) error {
	var ev BookAvailableEvent
	if err := json.Unmarshal(l.producer.sent[i].Value, &ev); err != nil {
		return err
	}
	return l.svc.HandleBookAvailable(ctx, &ev, attempt)
}

// outbox 返回发件箱里还没发的事件。
func (l *library) outbox(t *testing.T, ctx context.Context) []OutboxEntryOutput {
	out, err := l.svc.ListOutbox(ctx, &ListOutboxInput{})
	require.NoError(t, err)
	return out.Items
}

// subscriptions 返回这本书的订阅。
func (l *library) subscriptions(t *testing.T, ctx context.Context) []SubscriptionOutput {
	out, err := l.svc.ListSubscription(ctx, l.book)
	require.NoError(t, err)
	return out.Items
}

// notified 返回每位读者收到的通知数。
func (l *library) notified(t *testing.T, ctx context.Context) [3]int {
	var counts [3]int
	for i, r := range l.readers {
		out, err := l.svc.ListNotification(ctx, r)
		require.NoError(t, err)
		counts[i] = len(out.Items)
	}
	return counts
}

// TestNotifySubscribers 验证还书使可借册数从 0 变成 1 时，两位订阅者各收到一条通知，没订阅的第三人没有；重复投递不重复通知。
func TestNotifySubscribers(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)

	_, err := l.lending.ReturnBook(ctx, l.loan)
	require.NoError(t, err)
	require.Len(t, l.producer.sent, 1, "the event is sent right after the commit")
	assert.Contains(t, l.producer.sent[0].Key, "book:")
	assert.Empty(t, l.outbox(t, ctx))

	for range 3 {
		require.NoError(t, l.deliver(ctx, 0, 1))
	}
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
	for _, s := range l.subscriptions(t, ctx) {
		assert.Equal(t, "notified", s.Status)
	}

	// 书又被借走再还回：订阅已经结束，不再通知
	loan, err := l.lending.BorrowBook(ctx, &lendingservice.BorrowBookInput{ReaderID: l.readers[0], BookID: l.book})
	require.NoError(t, err)
	_, err = l.lending.ReturnBook(ctx, loan.ID)
	require.NoError(t, err)
	require.Len(t, l.producer.sent, 2)
	require.NoError(t, l.deliver(ctx, 1, 1))
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
}

// TestPartialFailure 检查部分读者发送失败时消息返回错误（队列重试），重试只补发失败的读者；
// 次数用完进死信后，改好配置重放（处理次数接着数）同样只补发失败的读者。
func TestPartialFailure(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)
	failing := l.readers[1]
	l.setDrill(biz.Drill{ReaderIDs: []uint64{failing}, Attempts: 2})

	_, err := l.lending.ReturnBook(ctx, l.loan)
	require.NoError(t, err)
	require.Error(t, l.deliver(ctx, 0, 1))
	assert.Equal(t, [3]int{1, 0, 0}, l.notified(t, ctx), "the other reader is notified on the first attempt")
	require.Error(t, l.deliver(ctx, 0, 2))
	subs := l.subscriptions(t, ctx)
	assert.Equal(t, [3]any{"waiting", 2, true}, [3]any{subs[1].Status, subs[1].Attempts, subs[1].LastError != ""})
	require.NoError(t, l.deliver(ctx, 0, 3), "the third attempt succeeds")
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))

	// 一直失败：重试次数用完后进死信；关掉演练开关后重放（处理次数是死信上记的加 1）
	db2 := idbtest.Open(t, bookdata.Tenancy)
	ctx = idbtest.Context(t, db2, bookdata.Tenancy)
	l2 := newLibrary(t, ctx, Config{PublishAfterCommit: true, FailReaderIDs: []uint64{failing}}, false)
	_, err = l2.lending.ReturnBook(ctx, l2.loan)
	require.NoError(t, err)
	for attempt := 1; attempt <= 3; attempt++ {
		require.Error(t, l2.deliver(ctx, 0, attempt))
	}
	assert.Equal(t, [3]int{1, 0, 0}, l2.notified(t, ctx))
	l2.setDrill(biz.Drill{})
	require.NoError(t, l2.deliver(ctx, 0, 4), "replaying the dead letter")
	require.NoError(t, l2.deliver(ctx, 0, 5), "replaying it twice")
	assert.Equal(t, [3]int{1, 1, 0}, l2.notified(t, ctx))
}

// TestOutbox 检查还书回滚时发件箱也回滚；不在提交后发送时事件留在发件箱，FlushOutbox 补发；队列故障时留在发件箱、记下原因。
func TestOutbox(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, true)
	_, err := l.lending.ReturnBook(ctx, l.loan)
	require.ErrorIs(t, err, lendingbiz.ErrDrill)
	assert.Empty(t, l.outbox(t, ctx), "the outbox rolls back with the return")
	assert.Empty(t, l.producer.sent)

	db = idbtest.Open(t, bookdata.Tenancy)
	ctx = idbtest.Context(t, db, bookdata.Tenancy)
	l = newLibrary(t, ctx, Config{}, false)
	l.producer.fail = true
	_, err = l.lending.ReturnBook(ctx, l.loan)
	require.NoError(t, err)
	_, err = l.svc.FlushOutbox(ctx)
	require.Error(t, err)
	pending := l.outbox(t, ctx)
	require.Len(t, pending, 1)
	assert.Equal(t, 1, pending[0].Attempts)
	assert.Equal(t, "return:1", pending[0].EventID)
	status, err := l.svc.OutboxStatus(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, status.Pending)
	assert.EqualValues(t, 1, status.Failed)
	assert.NotNil(t, status.OldestPendingAt)

	l.producer.fail = false
	sent, err := l.svc.FlushOutbox(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, sent)
	assert.Empty(t, l.outbox(t, ctx))
	out, err := l.svc.ListOutbox(ctx, &ListOutboxInput{All: true})
	require.NoError(t, err)
	require.Len(t, out.Items, 1, "All lists the events already sent")
	assert.Equal(t, "return:1", out.Items[0].EventID)
	assert.NotNil(t, out.Items[0].SentAt)
	require.NoError(t, l.deliver(ctx, 0, 1))
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
}

// TestOutboxPagesAndRelay 检查超过一批时回调只发自己的事件，补发任务一次能处理多批。
func TestOutboxPagesAndRelay(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	producer := &fakeProducer{}
	svc, repo := newNoticeService(producer, Config{PublishAfterCommit: true})
	for i := uint64(1); i <= 105; i++ {
		require.NoError(t, repo.AddOutbox(ctx, event.Return{LoanID: i, BookID: i, Available: 1}))
	}
	hook := svc.ReturnHook()
	hook.Committed(ctx, event.Return{LoanID: 105, BookID: 105, Available: 1})
	require.Len(t, producer.sent, 1)
	assert.Contains(t, string(producer.sent[0].Value), "return:105")
	first, err := svc.ListOutbox(ctx, &ListOutboxInput{})
	require.NoError(t, err)
	assert.Len(t, first.Items, 100)
	assert.True(t, first.HasMore)
	assert.EqualValues(t, 104, first.Total)
	last, err := svc.ListOutbox(ctx, &ListOutboxInput{Page: 2})
	require.NoError(t, err)
	require.Len(t, last.Items, 4)
	assert.Equal(t, "return:101", last.Items[0].EventID)
	assert.False(t, last.HasMore)
	all, err := svc.ListOutbox(ctx, &ListOutboxInput{All: true, Size: 2, Page: 2})
	require.NoError(t, err)
	require.Len(t, all.Items, 2)
	assert.Equal(t, "return:102", all.Items[0].EventID)
	assert.EqualValues(t, 105, all.Total)

	// 补发期间新写入的事件留给下一轮，避免任务在不断还书时无法结束。
	producer.before = func() {
		producer.before = nil
		require.NoError(t, repo.AddOutbox(ctx, event.Return{LoanID: 106, BookID: 106, Available: 1}))
	}
	n, err := svc.FlushOutbox(ctx)
	require.NoError(t, err)
	assert.Equal(t, 104, n)
	n, err = svc.FlushOutbox(ctx)
	require.NoError(t, err)
	assert.Equal(t, 1, n)
	require.Len(t, producer.sent, 106)
	status, err := svc.OutboxStatus(ctx)
	require.NoError(t, err)
	assert.Equal(t, &OutboxStatusOutput{}, status)
}

// TestOutboxLease 检查多个提交回调和补发任务争用同一事件，持有者退出后能重新领取，迟到的结果不能覆盖新租约。
func TestOutboxLease(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	producer := &fakeProducer{}
	svc, repo := newNoticeService(producer, Config{PublishAfterCommit: true})
	other, _ := newNoticeService(producer, Config{})
	ev := event.Return{LoanID: 1, BookID: 1, Available: 1}
	require.NoError(t, repo.AddOutbox(ctx, ev))
	entry, err := repo.PendingReturn(ctx, ev.LoanID)
	require.NoError(t, err)
	require.NotNil(t, entry)
	lease, err := repo.ClaimOutbox(ctx, entry.ID)
	require.NoError(t, err)
	require.Positive(t, lease)
	n, err := other.FlushOutbox(ctx)
	require.NoError(t, err)
	assert.Zero(t, n)
	svc.ReturnHook().Committed(ctx, ev)
	assert.Empty(t, producer.sent)

	// 模拟租约过期，不用让测试等待一分钟。
	conn, err := data.Tenancy.DB(ctx)
	require.NoError(t, err)
	require.NoError(t, conn.Exec("UPDATE notice_outbox SET lease_until_ms = 1 WHERE id = ?", entry.ID).Error)
	producer.before = func() {
		assert.Error(t, repo.MarkOutboxSent(ctx, entry.ID, 1))
		assert.Error(t, repo.MarkOutboxFailed(ctx, entry.ID, 1, errors.New("old failure")))
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() { svc.ReturnHook().Committed(ctx, ev) })
		wg.Go(func() { _, err := other.FlushOutbox(ctx); assert.NoError(t, err) })
	}
	wg.Wait()
	require.Len(t, producer.sent, 1)
	out, err := svc.ListOutbox(ctx, &ListOutboxInput{All: true})
	require.NoError(t, err)
	require.Len(t, out.Items, 1)
	assert.NotNil(t, out.Items[0].SentAt)
	assert.Zero(t, out.Items[0].Attempts)
}

// TestReturnClientDisconnects 检查客户端在还书提交后断开（请求的 ctx 取消）时，事件照常发出、标成已发送。
func TestReturnClientDisconnects(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)
	reqCtx, cancel := context.WithCancel(ctx)
	l.producer.before = cancel
	_, err := l.lending.ReturnBook(reqCtx, l.loan)
	require.NoError(t, err)
	assert.Len(t, l.producer.sent, 1)
	assert.Empty(t, l.outbox(t, ctx), "nothing is left for the relay job")
}

// TestInvalidSubscription 检查订阅的输入不合法时返回 biz 的校验错误（校验的用例在 biz 的测试里），什么都不建。
func TestInvalidSubscription(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	svc, _ := newNoticeService(&fakeProducer{}, Config{})
	_, err := svc.CreateSubscription(ctx, &CreateSubscriptionInput{})
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "%v", err)
	assert.Len(t, ve.Fields, 2)
	out, err := svc.ListSubscription(ctx, 0)
	require.NoError(t, err)
	assert.Empty(t, out.Items, "nothing is saved")
}

// TestInvalidEvent 检查不合法的事件返回 *mvalid.Error，由 entry 转成直接进死信。
func TestInvalidEvent(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	svc, _ := newNoticeService(&fakeProducer{}, Config{})
	err := svc.HandleBookAvailable(idbtest.Context(t, db, bookdata.Tenancy), &BookAvailableEvent{}, 1)
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "%v", err)
	assert.Len(t, ve.Fields, 3)
}

// TestEventWithoutLastSubscription 检查没有 last_subscription_id 的事件（加这一项之前的版本发的）返回 *mvalid.Error，
// 不会谁都没通知却算处理成功；读者的订阅还在等，下一次还书时照常收到提醒。
func TestEventWithoutLastSubscription(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{}, false)

	var ev BookAvailableEvent
	require.NoError(t, json.Unmarshal(fmt.Appendf(nil, `{"event_id":"return:0","book_id":%d}`, l.book), &ev))
	err := l.svc.HandleBookAvailable(ctx, &ev, 1)
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "%v", err)
	require.Len(t, ve.Fields, 1)
	assert.Equal(t, "last_subscription_id", ve.Fields[0].Field)
	assert.Zero(t, l.notified(t, ctx))
	for _, sub := range l.subscriptions(t, ctx) {
		assert.Equal(t, "waiting", sub.Status)
	}
}

// TestTenants 验证两个馆的图书、读者和借阅记录 ID 相同时，两次通知都完成，key 带租户，
// 一个馆的去重不影响另一个馆；认不出的租户返回 idb.ErrUnknownTenant。
func TestTenants(t *testing.T) {
	if bookdata.Tenancy != idb.TenantDBs {
		t.Skip("the module has no tenant databases")
	}
	db := idbtest.Open(t, bookdata.Tenancy)
	a, b := idbtest.WithTenant(t, db, "a"), idbtest.WithTenant(t, db, "b")
	la := newLibrary(t, a, Config{PublishAfterCommit: true}, false)
	lb := newLibrary(t, b, Config{PublishAfterCommit: true}, false)
	require.Equal(t, [2]uint64{la.loan, la.book}, [2]uint64{lb.loan, lb.book}, "the same local IDs")

	_, err := la.lending.ReturnBook(a, la.loan)
	require.NoError(t, err)
	_, err = lb.lending.ReturnBook(b, lb.loan)
	require.NoError(t, err)
	assert.Equal(t, "a:book:1", la.producer.sent[0].Key)
	assert.Equal(t, "b:book:1", lb.producer.sent[0].Key)
	require.NoError(t, la.deliver(a, 0, 1))
	require.NoError(t, lb.deliver(b, 0, 1))
	assert.Equal(t, [3]int{1, 1, 0}, la.notified(t, a))
	assert.Equal(t, [3]int{1, 1, 0}, lb.notified(t, b))

	err = la.deliver(mtenant.WithID(a, "zzz"), 0, 1)
	assert.ErrorIs(t, err, idb.ErrUnknownTenant)
}

// TestReplayOldEvent 检查旧事件重放时只补发还书时在等的读者：之后才来的订阅等的是下一次还书，
// 旧事件不能把它结束掉，否则下一次还书时这位读者收不到提醒。
func TestReplayOldEvent(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)
	l.setDrill(biz.Drill{ReaderIDs: []uint64{l.readers[1]}})

	// 第一次还书：读者 0 收到提醒，读者 1 一直失败，消息进死信
	_, err := l.lending.ReturnBook(ctx, l.loan)
	require.NoError(t, err)
	var ev BookAvailableEvent
	require.NoError(t, json.Unmarshal(l.producer.sent[0].Value, &ev))
	first := l.subscriptions(t, ctx)
	assert.Equal(t, first[1].ID, *ev.LastSubscriptionID, "the event carries the last subscription waiting at the return")
	for attempt := 1; attempt <= 3; attempt++ {
		require.Error(t, l.deliver(ctx, 0, attempt))
	}
	assert.Equal(t, [3]int{1, 0, 0}, l.notified(t, ctx))

	// 书又被借走，读者 0 再订阅：这是一条新的订阅，等的是下一次还书
	loan, err := l.lending.BorrowBook(ctx, &lendingservice.BorrowBookInput{ReaderID: l.readers[2], BookID: l.book})
	require.NoError(t, err)
	again, err := l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: l.readers[0], BookID: l.book})
	require.NoError(t, err)
	require.True(t, again.Created)
	assert.Greater(t, again.ID, *ev.LastSubscriptionID)

	// 故障排除后重放死信：只补发读者 1，读者 0 的新订阅还在等
	l.setDrill(biz.Drill{})
	require.NoError(t, l.deliver(ctx, 0, 4), "replaying the dead letter")
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
	subs := l.subscriptions(t, ctx)
	require.Len(t, subs, 3)
	assert.Equal(t, []string{"notified", "notified", "waiting"}, []string{subs[0].Status, subs[1].Status, subs[2].Status})

	// 第二次还书：读者 0 的新订阅收到提醒
	_, err = l.lending.ReturnBook(ctx, loan.ID)
	require.NoError(t, err)
	require.NoError(t, l.deliver(ctx, 1, 1))
	assert.Equal(t, [3]int{2, 1, 0}, l.notified(t, ctx))

	// 没人在等时还书：事件不通知任何人，之后才来的订阅不受它影响
	loan, err = l.lending.BorrowBook(ctx, &lendingservice.BorrowBookInput{ReaderID: l.readers[2], BookID: l.book})
	require.NoError(t, err)
	_, err = l.lending.ReturnBook(ctx, loan.ID)
	require.NoError(t, err)
	late, err := l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: l.readers[1], BookID: l.book})
	require.NoError(t, err)
	require.NoError(t, l.deliver(ctx, 2, 1))
	assert.Equal(t, [3]int{2, 1, 0}, l.notified(t, ctx))
	subs = l.subscriptions(t, ctx)
	assert.Equal(t, [2]any{late.ID, "waiting"}, [2]any{subs[len(subs)-1].ID, subs[len(subs)-1].Status})
}

// TestSubscribeOnce 检查同一位读者同时订阅同一本书几次，只有一条在等的订阅；收到提醒之后可以再订阅，
// 以前的记录都留着。
func TestSubscribeOnce(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)

	const n = 8
	outs, errs := make([]*CreateSubscriptionOutput, n), make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Go(func() {
			outs[i], errs[i] = l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: l.readers[2], BookID: l.book})
		})
	}
	wg.Wait()
	created := 0
	for i := range n {
		require.NoError(t, errs[i])
		assert.Equal(t, outs[0].ID, outs[i].ID, "every call returns the same subscription")
		if outs[i].Created {
			created++
		}
	}
	assert.Equal(t, 1, created)
	assert.Len(t, l.subscriptions(t, ctx), 3, "one subscription for each of the three readers")

	// 每还一次书、收到提醒之后再订阅：是一条新的订阅，结束的订阅有几条都可以
	loan := l.loan
	for round := 1; round <= 2; round++ {
		_, err := l.lending.ReturnBook(ctx, loan)
		require.NoError(t, err)
		require.NoError(t, l.deliver(ctx, round-1, 1))
		borrowed, err := l.lending.BorrowBook(ctx, &lendingservice.BorrowBookInput{ReaderID: l.readers[1], BookID: l.book})
		require.NoError(t, err)
		loan = borrowed.ID
		for i, want := range []bool{true, false} {
			out, err := l.svc.CreateSubscription(ctx, &CreateSubscriptionInput{ReaderID: l.readers[0], BookID: l.book})
			require.NoError(t, err)
			assert.Equal(t, want, out.Created, "round %d call %d", round, i)
		}
	}
	statuses := map[string]int{}
	for _, s := range l.subscriptions(t, ctx) {
		if s.ReaderID == l.readers[0] {
			statuses[s.Status]++
		}
	}
	assert.Equal(t, map[string]int{"notified": 2, "waiting": 1}, statuses)
}

// failNotification 在指定读者的通知和订阅都写入后模拟错误。
type failNotification struct {
	biz.NoticeRepo
	readerID uint64
	err      error
}

func (r failNotification) SaveNotification(ctx context.Context, sub *biz.Subscription, eventID string) (bool, error) {
	sent, err := r.NoticeRepo.SaveNotification(ctx, sub, eventID)
	if err == nil && sub.ReaderID == r.readerID {
		return false, r.err
	}
	return sent, err
}

// TestNotificationRollback 检查第二位读者的写入失败时，只回滚他的通知和订阅状态。
func TestNotificationRollback(t *testing.T) {
	db := idbtest.Open(t, data.Tenancy)
	ctx := idbtest.Context(t, db, data.Tenancy)
	l := newLibrary(t, ctx, Config{PublishAfterCommit: true}, false)
	_, err := l.lending.ReturnBook(ctx, l.loan)
	require.NoError(t, err)

	stop := errors.New("cancel notification")
	repo := failNotification{NoticeRepo: l.repo, readerID: l.readers[1], err: stop}
	l.svc.uc = biz.NewNoticeUsecase(repo, biz.Drill{}, nil)
	require.ErrorIs(t, l.deliver(ctx, 0, 1), stop)
	assert.Equal(t, [3]int{1, 0, 0}, l.notified(t, ctx))
	subs := l.subscriptions(t, ctx)
	require.Len(t, subs, 2)
	assert.Equal(t, biz.StatusNotified, subs[0].Status)
	assert.Equal(t, biz.StatusWaiting, subs[1].Status)

	l.setDrill(biz.Drill{})
	require.NoError(t, l.deliver(ctx, 0, 2))
	assert.Equal(t, [3]int{1, 1, 0}, l.notified(t, ctx))
}

// TestPrepareReturn 检查租约随发件箱一起提交。回调之前补发任务不能抢走，重复回调也不能多发。
func TestPrepareReturn(t *testing.T) {
	db := idbtest.Open(t, bookdata.Tenancy)
	ctx := idbtest.Context(t, db, bookdata.Tenancy)
	producer := &fakeProducer{}
	svc, repo := newNoticeService(producer, Config{PublishAfterCommit: true})
	other, _ := newNoticeService(producer, Config{})
	ev := event.Return{LoanID: 1, BookID: 1, Available: 1}
	var after event.AfterCommit
	require.NoError(t, data.Tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		after, err = event.Prepare(txCtx, svc.ReturnHook(), ev)
		return err
	}))
	require.NotNil(t, after)
	require.Empty(t, producer.sent)
	conn, err := data.Tenancy.DB(ctx)
	require.NoError(t, err)
	if conn.Name() != "sqlite" {
		// 其他驱动在提交后才尝试领取，先执行补发也只能发一次。
		n, err := other.FlushOutbox(ctx)
		require.NoError(t, err)
		require.Equal(t, 1, n)
		after(ctx)
		require.Len(t, producer.sent, 1)
		return
	}
	entry, err := repo.PendingReturn(ctx, ev.LoanID)
	require.NoError(t, err)
	require.NotNil(t, entry)
	otherEntry, lease, err := repo.ReserveOutbox(ctx, ev)
	require.NoError(t, err)
	require.Nil(t, otherEntry)
	require.Zero(t, lease)
	n, err := other.FlushOutbox(ctx)
	require.NoError(t, err)
	require.Zero(t, n)
	after(ctx)
	after(ctx)
	require.Len(t, producer.sent, 1)
	entry, err = repo.PendingReturn(ctx, ev.LoanID)
	require.NoError(t, err)
	require.Nil(t, entry)
}
