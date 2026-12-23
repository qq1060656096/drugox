package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/bookimport/service"
)

// Consumer 是本模块的消费者：每个消费组一个方法，方法的签名就是 mqueue.Handler，在 module.go 的 Consumers 里
// 交给对应的消费组。
type Consumer struct {
	svc func() *service.BookImportService
}

// NewConsumer 创建本模块的消费者。消费者在 Boot 之前创建，svc 在处理消息时才调用，那时应用已经 Boot。
func NewConsumer(svc func() *service.BookImportService) *Consumer {
	return &Consumer{svc: svc}
}

// BookImport 处理一条导入消息（消费组 book.importer）：解码成 service.Item 后交给
// service.BookImportService.HandleBookImport。消息无法解码时返回 mqueue.Permanent，直接进死信。
func (c *Consumer) BookImport(ctx context.Context, msg mqueue.TopicMessage) error {
	var it service.Item
	if err := json.Unmarshal(msg.Value, &it); err != nil {
		return mqueue.Permanent(fmt.Errorf("bookimport: decode message at offset %d: %w", msg.Offset, err))
	}
	if err := c.svc().HandleBookImport(ctx, &it); err != nil {
		return consumeError(fmt.Errorf("bookimport: import book %q: %w", it.ISBN, err))
	}
	return nil
}

// consumeError 把 service 返回的错误转成队列的错误：图书不合法（*mvalid.Error）、租户有问题（idb.ErrUnknownTenant）时再试也不会成功，
// 包成 mqueue.Permanent 直接进死信；图书不合法时错误后面接上各字段翻译后的提示语，用 "; " 连接，死信里能看到原因。
// 其他错误（如数据库故障）原样返回，由队列按配置重试。
func consumeError(err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return mqueue.Permanent(fmt.Errorf("%w: %s", err, strings.Join(msgs, "; ")))
	}
	if errors.Is(err, idb.ErrUnknownTenant) {
		return mqueue.Permanent(err)
	}
	return err
}
