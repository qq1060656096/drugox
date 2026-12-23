package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/service"
)

// Consumer 是本模块的消费者：每个消费组一个方法，方法的签名就是 mqueue.Handler，在 module.go 的 Consumers 里
// 交给对应的消费组。
type Consumer struct {
	svc func() *service.NoticeService
}

// NewConsumer 创建本模块的消费者。消费者在 Boot 之前创建，svc 在处理消息时才调用，那时应用已经 Boot。
func NewConsumer(svc func() *service.NoticeService) *Consumer {
	return &Consumer{svc: svc}
}

// BookAvailable 处理一条可借消息（消费组 notice.notifier）：解码成 service.BookAvailableEvent，连同这是第几次处理
// 交给 service.NoticeService.HandleBookAvailable。消息无法解码时返回 mqueue.Permanent，直接进死信。
func (c *Consumer) BookAvailable(ctx context.Context, msg mqueue.TopicMessage) error {
	var ev service.BookAvailableEvent
	if err := json.Unmarshal(msg.Value, &ev); err != nil {
		return mqueue.Permanent(fmt.Errorf("notice: decode message at offset %d: %w", msg.Offset, err))
	}
	if err := c.svc().HandleBookAvailable(ctx, &ev, msg.Attempt); err != nil {
		return consumeError(err)
	}
	return nil
}

// consumeError 把 service 返回的错误转成队列的错误，和 http.go 的 httpError 对应：事件不合法（*mvalid.Error）、
// 读者或图书不存在、租户有问题（idb.ErrUnknownTenant）时再试也不会成功，包成 mqueue.Permanent 直接进死信；事件不合法时错误后面接上各字段
// 翻译后的提示语，用 "; " 连接，死信里能看到原因。其他错误（如有读者发送失败、数据库故障）原样返回，由队列按配置重试。
func consumeError(err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return mqueue.Permanent(fmt.Errorf("%w: %s", err, strings.Join(msgs, "; ")))
	}
	if errors.Is(err, biz.ErrReaderNotFound) || errors.Is(err, biz.ErrBookNotFound) || errors.Is(err, idb.ErrUnknownTenant) {
		return mqueue.Permanent(err)
	}
	return err
}
