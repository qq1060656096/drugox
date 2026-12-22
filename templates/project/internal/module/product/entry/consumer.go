//drugox:file queue || consume

package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	//drugox:if crud
	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	//drugox:end
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// Consumer 是本模块的消费者：每个消费组一个方法，方法的签名就是 mqueue.Handler，在 module.go 的 Consumers 里
// 交给对应的消费组。方法把消息解码成 service 的事件，调用 service，再用 consumeError 转换返回的错误。
type Consumer struct {
	log *slog.Logger
	svc func() *service.ProductService
}

// NewConsumer 创建本模块的消费者，处理成功后用 log 写日志。消费者在 Boot 之前创建，所以交给它的是取 service 的
// 函数 svc：处理消息时才调用，那时应用已经 Boot。
func NewConsumer(log *slog.Logger, svc func() *service.ProductService) *Consumer {
	return &Consumer{log: log, svc: svc}
}

//drugox:if queue

// ProductCreated 处理新建事件：解码后交给 service.ProductService.HandleProductCreated，成功后写一行日志。
// 消息无法解码时返回 mqueue.Permanent：重试也不会成功，直接进死信。
func (c *Consumer) ProductCreated(ctx context.Context, msg mqueue.TopicMessage) error {
	var ev service.ProductCreatedEvent
	if err := json.Unmarshal(msg.Value, &ev); err != nil {
		return mqueue.Permanent(fmt.Errorf("product: decode created event at offset %d: %w", msg.Offset, err))
	}
	if err := c.svc().HandleProductCreated(ctx, &ev); err != nil {
		return consumeError(err)
	}
	c.log.InfoContext(ctx, "product created", "id", ev.ID, "name", ev.Name)
	return nil
}

//drugox:end
//drugox:if consume

// Product 处理 topic shop.product.changed 的一条消息：解码后交给 service.ProductService.HandleProduct，成功后写一行日志。
// 消息可能是别的系统写的，格式不归这里管：空消息、无法解码的消息返回 mqueue.Permanent，直接进死信，不挡住后面的消息。
func (c *Consumer) Product(ctx context.Context, msg mqueue.TopicMessage) error {
	if len(msg.Value) == 0 {
		return mqueue.Permanent(fmt.Errorf("product: empty message at offset %d", msg.Offset))
	}
	var ev service.ProductEvent
	if err := json.Unmarshal(msg.Value, &ev); err != nil {
		return mqueue.Permanent(fmt.Errorf("product: decode message at offset %d: %w", msg.Offset, err))
	}
	if err := c.svc().HandleProduct(ctx, &ev); err != nil {
		return consumeError(err)
	}
	c.log.InfoContext(ctx, "product message handled") // ctx 里带着 topic、分区和位置，日志里都有
	return nil
}

//drugox:end

// consumeError 把 service 返回的错误转成队列的错误。再试也不会成功的包成 mqueue.Permanent，直接进死信：事件不合法
// （*mvalid.Error）和下面单独判断的几种；事件不合法时错误后面接上各字段翻译后的提示语，用 "; " 连接，死信里能看到原因。
// 其他错误（如数据库、接口故障）原样返回，按消费组配置的 attempts、backoff 重试。
func consumeError(err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return mqueue.Permanent(fmt.Errorf("%w: %s", err, strings.Join(msgs, "; ")))
	}
	//drugox:if crud
	// 记录不存在，租户有问题：和 http.go 的 httpError 对应
	if errors.Is(err, biz.ErrNotFound) || errors.Is(err, bizdb.ErrUnknownTenant) {
		return mqueue.Permanent(err)
	}
	//drugox:end
	//drugox:if consume
	if errors.Is(err, service.ErrRejected) {
		return mqueue.Permanent(err)
	}
	//drugox:end
	return err
}
