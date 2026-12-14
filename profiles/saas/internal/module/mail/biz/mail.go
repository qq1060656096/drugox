// Package biz 是 mail 模块的业务层：领域对象 Mail、待发送邮件的队列 MailQueue、发送邮件的 Mailer
// 和业务规则 MailUsecase。
//
// 它不依赖 HTTP、消息队列和邮件服务：MailQueue、Mailer 由 data 包实现，
// service 包把 HTTP 请求和队列里的消息转成 Mail 后调用 MailUsecase。单元测试把两个接口换成假的。
package biz

import "context"

// Mail 是一封邮件。
type Mail struct {
	// ID 是这封邮件在队列里的唯一标识，发送前由消费者填上：同一条消息重复投递时不变，
	// 交给 Mailer 用来去重（如邮件服务的幂等键）。写进队列时为空。
	ID string
	// To 是收件人的邮箱地址。同一个收件人的邮件写到同一个分区，按提交的顺序发送。
	To string
	// Subject 是标题。
	Subject string
	// Body 是正文（纯文本）。
	Body string
}

// Receipt 是邮件写进队列的位置。
type Receipt struct {
	// Partition 是写到的分区。
	Partition int
	// Offset 是在分区里的位置，和 queue consumer lag 等命令里的 offset 一样。
	Offset int64
}

// MailQueue 是 MailUsecase 存放待发送邮件的队列（接口定义在使用方），data 包实现它。
type MailQueue interface {
	// Publish 把 m 写进队列，返回写到的位置。返回 nil 时已经写入；返回错误时可能已经写入，重发会产生重复。
	Publish(ctx context.Context, m Mail) (Receipt, error)
}

// Mailer 发送邮件（接口定义在使用方），data 包实现它。
type Mailer interface {
	// Send 发送 m。失败时返回错误，按配置原地重试，次数用完后进死信。
	Send(ctx context.Context, m Mail) error
}

// MailUsecase 是邮件的业务规则：提交时只写进队列、立即返回，由消费者在后台发送，
// 邮件服务暂时不可用时自动重试，不拖慢提交邮件的请求。
type MailUsecase struct {
	queue  MailQueue
	mailer Mailer
}

// NewMailUsecase 创建 MailUsecase：待发送的邮件写进 queue，由 mailer 发送。
func NewMailUsecase(queue MailQueue, mailer Mailer) *MailUsecase {
	return &MailUsecase{queue: queue, mailer: mailer}
}

// Submit 把 m 写进待发送的队列，返回写到的位置。
func (uc *MailUsecase) Submit(ctx context.Context, m Mail) (Receipt, error) {
	return uc.queue.Publish(ctx, m)
}

// Deliver 发送队列里的一封邮件。投递是至少一次，同一封邮件可能交给 Deliver 多次，
// m.ID 不变，Mailer 用它去重。
func (uc *MailUsecase) Deliver(ctx context.Context, m Mail) error {
	return uc.mailer.Send(ctx, m)
}
