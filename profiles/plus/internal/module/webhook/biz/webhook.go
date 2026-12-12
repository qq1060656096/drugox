// Package biz 是 webhook 模块的业务层：领域对象 Event、发送事件的接口 EventQueue 和业务规则 WebhookUsecase。
//
// 它不依赖 HTTP 和消息队列：EventQueue 由 data 包用 Kafka 上的 topic 实现，
// service 包把 HTTP 请求和队列里的消息转成 Event 后调用 WebhookUsecase。单元测试把 EventQueue 换成假的。
package biz

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
)

// ErrInvalidBody 表示事件的内容不是合法的 JSON，重试也不会成功。
var ErrInvalidBody = errors.New("webhook: body is not valid json")

// Event 是收到的一个 webhook。
type Event struct {
	// Source 是来源，如 github。同一个来源的事件写到同一个分区，按收到的顺序处理。
	Source string
	// Body 是原样的请求体。
	Body []byte
}

// Receipt 是事件写进队列的位置。
type Receipt struct {
	// Partition 是写到的分区。
	Partition int
	// Position 是在分区里的位置（Kafka 的 offset），和 queue dead-letter show 等命令里的位置一样。
	Position string
}

// EventQueue 是 WebhookUsecase 发送事件用的队列（接口定义在使用方），data 包实现它。
type EventQueue interface {
	// Publish 发送 ev，返回写到的位置。返回 nil 时事件已经写进队列；返回错误时可能已经写入，重发会产生重复。
	Publish(ctx context.Context, ev Event) (Receipt, error)
}

// WebhookUsecase 是 webhook 的业务规则：收到时只写进队列、尽快返回，内容在消费者里检查和处理。
type WebhookUsecase struct {
	queue EventQueue
	log   *slog.Logger
}

// NewWebhookUsecase 创建 WebhookUsecase：事件写进 queue，处理结果记在 log 里。
func NewWebhookUsecase(queue EventQueue, log *slog.Logger) *WebhookUsecase {
	return &WebhookUsecase{queue: queue, log: log}
}

// Receive 把收到的 ev 原样写进队列，不检查内容，返回写到的位置。
func (uc *WebhookUsecase) Receive(ctx context.Context, ev Event) (Receipt, error) {
	return uc.queue.Publish(ctx, ev)
}

// Process 处理队列里的一个事件：内容不是合法的 JSON 时返回 ErrInvalidBody，否则记一条日志。
// 投递是至少一次，同一个事件可能处理多次：真正的处理（如写库、调用别的服务）要能重复执行，
// 按事件里的业务 ID 判断是否处理过。
func (uc *WebhookUsecase) Process(ctx context.Context, ev Event) error {
	if !json.Valid(ev.Body) {
		return ErrInvalidBody
	}
	uc.log.InfoContext(ctx, "webhook processed", slog.String("source", ev.Source), slog.Int("bytes", len(ev.Body)))
	return nil
}
