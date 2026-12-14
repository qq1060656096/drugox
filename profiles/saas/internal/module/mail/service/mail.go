// Package service 是 mail 模块的应用层：定义各入口共用的输入输出类型，校验输入，
// 转成 biz.Mail 调用 biz.MailUsecase，再把结果转成输出。
//
// 它不知道是谁在调用：HTTP 接口和队列的消费者都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra、mqueue。返回的错误：
//
//	*mvalid.Error   输入没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	其他错误        原样返回（如队列故障、邮件服务故障）
package service

import (
	"context"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
)

// 输入类型的 json 标签名既是 HTTP 请求体、队列里消息的字段名，也是校验错误里的字段名；校验规则写在 validate 标签里。

// SendInput 是提交一封邮件的输入。
type SendInput struct {
	// To 是收件人的邮箱地址，必填，最长 254 个字符。
	To string `json:"to" validate:"required,email,max=254"`
	// Subject 是标题，必填，最长 200 个字符。
	Subject string `json:"subject" validate:"required,max=200"`
	// Body 是正文（纯文本），最长 20000 个字符。
	Body string `json:"body" validate:"max=20000"`
}

// SendOutput 是邮件写进队列的位置。
type SendOutput struct {
	// Partition 是写到的分区。
	Partition int `json:"partition"`
	// Offset 是在分区里的位置，和 queue consumer lag 等命令里的 offset 一样。
	Offset int64 `json:"offset"`
}

// DeliverInput 是从队列里取出的一封邮件，字段和规则同 SendInput：
// 发送后才改了规则时，队列里的旧邮件可能通不过校验，这样的邮件重试也不会成功。
type DeliverInput struct {
	// ID 是这封邮件在队列里的唯一标识，由处理函数按消息的 topic、分区、位置填上，不在消息内容里。
	ID string `json:"-"`
	// To 是收件人的邮箱地址。
	To string `json:"to" validate:"required,email,max=254"`
	// Subject 是标题。
	Subject string `json:"subject" validate:"required,max=200"`
	// Body 是正文。
	Body string `json:"body" validate:"max=20000"`
}

// MailService 是邮件的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
// 别的模块要发邮件时也调用它的 Send（在 Requires 里写上 mail）。
type MailService struct {
	uc *biz.MailUsecase
}

// NewMailService 创建 MailService。
func NewMailService(uc *biz.MailUsecase) *MailService {
	return &MailService{uc: uc}
}

// Send 校验 in，把邮件写进待发送的队列，返回写到的位置。邮件由消费组 mail.deliver 在后台发送。
func (s *MailService) Send(ctx context.Context, in SendInput) (SendOutput, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return SendOutput{}, err
	}
	r, err := s.uc.Submit(ctx, biz.Mail{To: in.To, Subject: in.Subject, Body: in.Body})
	if err != nil {
		return SendOutput{}, err
	}
	return SendOutput{Partition: r.Partition, Offset: r.Offset}, nil
}

// Deliver 校验 in 并发送这封邮件。
func (s *MailService) Deliver(ctx context.Context, in DeliverInput) error {
	if err := mvalid.Validate(ctx, in); err != nil {
		return err
	}
	return s.uc.Deliver(ctx, biz.Mail{ID: in.ID, To: in.To, Subject: in.Subject, Body: in.Body})
}
