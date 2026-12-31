package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/biz"
)

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// FlushOutbox 分批补发任务开始时已存在的事件。每次只领取将要发送的一条，
// 发送失败就停止，保留已经完成的进度。其他请求或进程正在发的事件由领取它的一方负责。
func (s *NoticeService) FlushOutbox(ctx context.Context) (int, error) {
	through, err := s.uc.LastPendingID(ctx)
	if err != nil {
		return 0, err
	}
	sent := 0
	for after := uint64(0); after < through; {
		entries, err := s.uc.RelayBatch(ctx, after, through)
		if err != nil {
			return sent, err
		}
		if len(entries) == 0 {
			break
		}
		for _, e := range entries {
			ok, err := s.publish(ctx, e, 0)
			if err != nil {
				return sent, err
			}
			if ok {
				sent++
			}
			after = e.ID
		}
	}
	return sent, nil
}

// publish 与提交回调、其他补发任务竞争同一条事件。发送成功到记账之间进程退出仍可能重复投递，
// 消费者按 (event_id, reader_id) 去重。
func (s *NoticeService) publish(ctx context.Context, e *biz.OutboxEntry, lease int64) (bool, error) {
	value, err := json.Marshal(BookAvailableEvent{EventID: e.EventID, BookID: e.BookID, LastSubscriptionID: &e.LastSubscriptionID})
	if err != nil {
		return false, err
	}
	// 提交耗时过长时原租约可能已失效，必须重新竞争，不能用过期凭据发送。
	if lease == 0 || time.Now().UnixMilli() >= lease {
		lease, err = s.uc.ClaimOutbox(ctx, e.ID)
		if err != nil || lease == 0 {
			return false, err
		}
	}

	// 生产者有自己的超时，同时在租约结束前留出记账时间。
	sendCtx, cancel := context.WithDeadline(ctx, time.UnixMilli(lease).Add(-5*time.Second))
	_, err = s.producer.Send(sendCtx, s.topic, mqueue.Message{Key: Key(ctx, e.BookID), Value: value})
	cancel()
	if err != nil {
		if merr := s.uc.MarkOutboxFailed(ctx, e.ID, lease, err); merr != nil {
			s.log.ErrorContext(ctx, "record outbox failure failed", "event_id", e.EventID, "error", merr)
		}
		return false, fmt.Errorf("notice: send %s: %w", e.EventID, err)
	}
	if err := s.uc.MarkOutboxSent(ctx, e.ID, lease); err != nil {
		return false, fmt.Errorf("notice: mark %s sent: %w", e.EventID, err)
	}
	return true, nil
}

// Key 返回图书 bookID 的可借消息的 key：同一本书的事件在同一个分区里按顺序处理。
// 多租户项目里带上租户 ID（<租户>:book:<id>），不同馆 ID 相同的书不会挤在一起排队。
func Key(ctx context.Context, bookID uint64) string {
	key := "book:" + strconv.FormatUint(bookID, 10)
	if id, err := mtenant.ID(ctx); err == nil {
		key = id + ":" + key
	}
	return key
}

// BookAvailableEvent 是可借事件：FlushOutbox 把发件箱里的事件以 JSON 发到队列，本模块的消费组处理它。
// json 标签名也是校验错误里的字段名。
type BookAvailableEvent struct {
	// EventID 是事件 ID，通知读者时按 (event_id, reader_id) 去重。
	EventID string `json:"event_id" validate:"required"`
	// BookID 是变成可借的图书。
	BookID uint64 `json:"book_id" validate:"required"`
	// LastSubscriptionID 是还书时在等这本书的订阅里最大的 ID，没人在等时是 0：只通知 ID 不超过它的订阅，
	// 事件重试、重放死信时不会碰还书之后才来的订阅。用指针分清 0 和没有这一项：没有时不知道该通知谁，
	// 当成 0 会谁都不通知却算处理成功，所以返回错误，让消息进死信。
	LastSubscriptionID *uint64 `json:"last_subscription_id" validate:"required"`
}

// HandleBookAvailable 处理一条可借事件（biz.NoticeUsecase.NotifySubscribers）：给还书时在等这本书的每位读者发提醒。
// attempt 是这条消息第几次处理（mqueue.TopicMessage 的 Attempt），演练开关按它模拟失败。消费者（entry.Consumer）
// 把消息解码后调用它。事件不合法时返回 *mvalid.Error，租户有问题时返回 idb.ErrUnknownTenant，由 entry 转成
// 直接进死信；有读者发送失败时返回错误，由队列重试或进死信，重试和重放死信时只补发失败的读者。
func (s *NoticeService) HandleBookAvailable(ctx context.Context, ev *BookAvailableEvent, attempt int) error {
	if err := mvalid.Validate(ctx, ev); err != nil {
		return err
	}
	return s.uc.NotifySubscribers(ctx, &biz.Available{EventID: ev.EventID, BookID: ev.BookID, LastSubscriptionID: *ev.LastSubscriptionID}, attempt, s.saveNotification)
}

// saveNotification 按读者分别提交，某位读者失败时保留其他读者已经收到的通知。
func (s *NoticeService) saveNotification(ctx context.Context, sub *biz.Subscription, eventID string) (bool, error) {
	var sent bool
	err := s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		sent, err = s.uc.SaveNotification(txCtx, sub, eventID)
		return err
	})
	return sent && err == nil, err
}

// ReturnHook 返回接到 lending 模块的还书钩子：可借册数从 0 变成 1 时，在还书的事务里把事件写进发件箱
// （biz.NoticeUsecase.RecordReturn）；提交后按 PublishAfterCommit 立刻发送，发送失败时留在发件箱里，由任务 notice:relay 补发。
func (s *NoticeService) ReturnHook() event.Hook { return returnHook{s} }

type returnHook struct{ s *NoticeService }

// PrepareReturn 在事务内写发件箱。回调只带上这次还书的事件值和租约，提交后才允许发消息。
func (h returnHook) PrepareReturn(ctx context.Context, ev event.Return) (event.AfterCommit, error) {
	if !h.s.cfg.PublishAfterCommit {
		return nil, h.Returned(ctx, ev)
	}
	if !biz.BookBecameAvailable(ev) {
		return nil, nil
	}
	e, lease, err := h.s.uc.ReserveReturn(ctx, ev)
	if err != nil {
		return nil, err
	}
	if e == nil {
		return func(outer context.Context) { h.Committed(outer, ev) }, nil
	}
	var once sync.Once
	return func(outer context.Context) {
		once.Do(func() {
			h.send(context.WithoutCancel(outer), ev.LoanID, e, lease)
		})
	}, nil
}

// Returned 在还书事务中记录待发送的通知。
func (h returnHook) Returned(ctx context.Context, ev event.Return) error {
	return h.s.uc.RecordReturn(ctx, ev)
}

// Committed 在还书提交成功后按配置尝试发送通知。客户端这时断开不影响发送和标成已发送：不跟着请求的 ctx 取消，
// 只处理这次还书的事件，不抢其他请求的工作。
func (h returnHook) Committed(ctx context.Context, ev event.Return) {
	if !biz.BookBecameAvailable(ev) || !h.s.cfg.PublishAfterCommit {
		return
	}
	ctx = context.WithoutCancel(ctx)
	h.send(ctx, ev.LoanID, nil, 0)
}

func (h returnHook) send(ctx context.Context, loanID uint64, e *biz.OutboxEntry, lease int64) {
	var err error
	if e == nil {
		e, err = h.s.uc.PendingReturn(ctx, loanID)
	}
	if err == nil && e != nil {
		_, err = h.s.publish(ctx, e, lease)
	}
	if err != nil {
		h.s.log.WarnContext(ctx, "send outbox after return failed; run job notice:relay to retry", "loan_id", loanID, "error", err)
	}
}
