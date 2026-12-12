package entry

import (
	"context"
	"errors"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/service"
)

// Queue 是 webhook 在消息队列上的入口：处理 topic webhook_received 的消息。
// 消息的格式和 data 包发送的一致：key 是来源，内容是原样的请求体。
type Queue struct {
	svc func() *service.WebhookService
}

// NewQueue 创建调用 svc() 的消费者入口。模块的 Consumers 在 Boot 之前调用，那时还没有 service，
// 所以传的是取 service 的函数，处理消息时 Boot 已经创建好 service。
func NewQueue(svc func() *service.WebhookService) *Queue {
	return &Queue{svc: svc}
}

// Process 是消费者 webhook_process 的处理函数。内容不是合法的 JSON 时重试也不会成功，
// 返回 mqueue.Permanent，跳过所有重试直接进死信；其他错误按配置原地重试、转到重试 topic，最后进死信。
func (q *Queue) Process(ctx context.Context, msg mqueue.Message) error {
	err := q.svc().Process(ctx, service.ProcessInput{Source: msg.Key, Body: msg.Value})
	if errors.Is(err, biz.ErrInvalidBody) {
		return mqueue.Permanent(err)
	}
	return err
}
