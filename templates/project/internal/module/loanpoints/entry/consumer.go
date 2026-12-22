package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/loanpoints/service"
)

// Consumer 是本模块的消费者：每个消费组一个方法，方法的签名就是 mqueue.Handler，在 module.go 的 Consumers 里
// 交给对应的消费组。
type Consumer struct {
	svc func() *service.PointService
}

// NewConsumer 创建本模块的消费者。消费者在 Boot 之前创建，svc 在处理消息时才调用，那时应用已经 Boot。
func NewConsumer(svc func() *service.PointService) *Consumer {
	return &Consumer{svc: svc}
}

// LoanReturned 处理一条还书消息（消费组 loanpoints.award）：解码成 service.LoanReturnedEvent 后交给
// service.PointService.HandleLoanReturned。消息是老系统写的，格式不归这里管：空的、无法解码的返回 mqueue.Permanent，
// 直接进死信，不挡住后面的消息。
func (c *Consumer) LoanReturned(ctx context.Context, msg mqueue.TopicMessage) error {
	if len(msg.Value) == 0 {
		return mqueue.Permanent(fmt.Errorf("loanpoints: empty message at offset %d", msg.Offset))
	}
	var ev service.LoanReturnedEvent
	if err := json.Unmarshal(msg.Value, &ev); err != nil {
		return mqueue.Permanent(fmt.Errorf("loanpoints: decode message at offset %d: %w", msg.Offset, err))
	}
	if err := c.svc().HandleLoanReturned(ctx, &ev); err != nil {
		return consumeError(err)
	}
	return nil
}

// consumeError 把 service 返回的错误转成队列的错误：消息缺字段（*mvalid.Error）、接口拒绝了内容（service.ErrRejected）
// 时再试也不会成功，包成 mqueue.Permanent 直接进死信；缺字段时错误后面接上各字段翻译后的提示语，用 "; " 连接，
// 死信里能看到原因。其他错误（连不上、超时、接口故障）原样返回，由队列按配置重试。
func consumeError(err error) error {
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return mqueue.Permanent(fmt.Errorf("%w: %s", err, strings.Join(msgs, "; ")))
	}
	if errors.Is(err, service.ErrRejected) {
		return mqueue.Permanent(err)
	}
	return err
}
