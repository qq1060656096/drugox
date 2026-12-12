// Package biztest 提供 biz.MailQueue 和 biz.Mailer 的内存实现，给 biz、service、entry 的单元测试用，
// 不要在正式代码里引用。真正发送到 MySQL 上的队列由 data 包的单元测试（假的 topic）和 cmd/app 的集成测试覆盖。
package biztest

import (
	"context"
	"errors"
	"strconv"
	"sync"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
)

// ErrQueue 是 Queue 在 Fail 为 true 时返回的错误，模拟队列故障。
var ErrQueue = errors.New("queue unavailable")

// ErrMailer 是 Mailer 在 Fail 为 true 时返回的错误，模拟邮件服务故障。
var ErrMailer = errors.New("mail server unavailable")

// Queue 是内存里的 biz.MailQueue，记下写进队列的邮件，可以并发使用。
type Queue struct {
	// Fail 为 true 时 Publish 返回 ErrQueue，不记录邮件。
	Fail bool

	mu    sync.Mutex
	mails []biz.Mail
}

var _ biz.MailQueue = (*Queue)(nil)

// Publish 记下 m，返回分区 0、位置是从 0 开始的序号。
func (q *Queue) Publish(_ context.Context, m biz.Mail) (biz.Receipt, error) {
	if q.Fail {
		return biz.Receipt{}, ErrQueue
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	q.mails = append(q.mails, m)
	return biz.Receipt{Partition: 0, Position: strconv.Itoa(len(q.mails) - 1)}, nil
}

// Mails 返回写进队列的邮件，按写入的顺序。
func (q *Queue) Mails() []biz.Mail {
	q.mu.Lock()
	defer q.mu.Unlock()
	return append([]biz.Mail(nil), q.mails...)
}

// Mailer 是内存里的 biz.Mailer，记下发送的邮件，可以并发使用。
type Mailer struct {
	// Fail 为 true 时 Send 返回 ErrMailer，不记录邮件。
	Fail bool

	mu   sync.Mutex
	sent []biz.Mail
}

var _ biz.Mailer = (*Mailer)(nil)

// Send 记下 m。
func (m *Mailer) Send(_ context.Context, mail biz.Mail) error {
	if m.Fail {
		return ErrMailer
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = append(m.sent, mail)
	return nil
}

// Sent 返回发送过的邮件，按发送的顺序。
func (m *Mailer) Sent() []biz.Mail {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]biz.Mail(nil), m.sent...)
}
