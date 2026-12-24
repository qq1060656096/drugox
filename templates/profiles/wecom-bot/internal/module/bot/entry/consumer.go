package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot/service"
)

// Consumer 是本模块的消费者：每个消费组一个方法，方法的签名就是 mqueue.Handler，在 module.go 的 Consumers 里
// 交给对应的消费组。
type Consumer struct {
	svc func() *service.BotService
}

// NewConsumer 创建本模块的消费者。消费者在 Boot 之前创建，svc 在处理消息时才调用，那时应用已经 Boot。
func NewConsumer(svc func() *service.BotService) *Consumer {
	return &Consumer{svc: svc}
}

// Question 处理一个问题（消费组 bot.answerer）：解码成 service.Question 后交给 service.BotService.HandleQuestion。
// 消息无法解码时返回 mqueue.Permanent，直接丢弃。
func (c *Consumer) Question(ctx context.Context, msg mqueue.TopicMessage) error {
	var q service.Question
	if err := json.Unmarshal(msg.Value, &q); err != nil {
		return mqueue.Permanent(fmt.Errorf("bot: decode message at offset %d: %w", msg.Offset, err))
	}
	return consumeError(c.svc().HandleQuestion(ctx, &q))
}

// consumeError 把 service 返回的错误转成队列的错误：地址过期、企业微信拒绝（*iwecom.APIError）时再试也不会成功，
// 包成 mqueue.Permanent；其他错误（如断网）原样返回，由队列按配置重试。
func consumeError(err error) error {
	if _, rejected := errors.AsType[*iwecom.APIError](err); rejected || errors.Is(err, service.ErrExpired) {
		return mqueue.Permanent(err)
	}
	return err
}
