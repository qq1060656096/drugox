package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

// Queue 是邮件在消息队列上的入口：处理 topic mail_send 的消息。
// 消息的格式和 data 包发送的一致：key 是收件人，内容是 JSON，字段同 service.DeliverInput。
type Queue struct {
	svc func() *service.MailService
}

// NewQueue 创建调用 svc() 的消费者入口。模块的 Consumers 在 Boot 之前调用，那时还没有 service，
// 所以传的是取 service 的函数，处理消息时 Boot 已经创建好 service。
func NewQueue(svc func() *service.MailService) *Queue {
	return &Queue{svc: svc}
}

// Deliver 是消费者 mail_deliver 的处理函数。消息解不出来、通不过校验时重试也不会成功，
// 返回 mqueue.Permanent，跳过所有重试直接进死信；发送失败按配置原地重试、转到重试 topic，最后进死信。
func (q *Queue) Deliver(ctx context.Context, msg mqueue.Message) error {
	var in service.DeliverInput
	if err := json.Unmarshal(msg.Value, &in); err != nil {
		return mqueue.Permanent(fmt.Errorf("decode mail: %w", err))
	}
	// 消息最初的 topic、分区、位置：从重试 topic 读到、重复投递时都不变，用作去重的 ID
	in.ID = msg.Topic + "-" + strconv.Itoa(msg.Partition) + "-" + msg.Position
	err := q.svc().Deliver(ctx, in)
	if _, ok := errors.AsType[*mvalid.Error](err); ok {
		return mqueue.Permanent(err)
	}
	return err
}
