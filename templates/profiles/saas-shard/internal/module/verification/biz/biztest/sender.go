package biztest

import (
	"context"
	"slices"
	"sync"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
)

// Message 是 Sender 收到的一次发送。
type Message struct {
	// ContactType 是发给谁的类型。
	ContactType int8
	// Contact 是发给谁。
	Contact string
	// Purpose 是用途。
	Purpose int8
	// Code 是验证码的原文。
	Code string
}

// Sender 是不真的发的 biz.Sender：把收到的验证码记在内存里，可以并发使用。零值就能用。
type Sender struct {
	// Unsupported 为 true 时 Supports 返回 false，模拟这个地区的手机号发不了。
	Unsupported bool
	// Err 不是 nil 时 SendCode 记下这一次之后返回它，模拟发送失败。
	Err error

	mu   sync.Mutex
	sent []Message
}

var _ biz.Sender = (*Sender)(nil)

// Supports 按 Unsupported 返回。
func (s *Sender) Supports(int8, string) bool {
	return !s.Unsupported
}

// SendCode 记下这一次发送，返回 Err。
func (s *Sender) SendCode(_ context.Context, contactType int8, contact string, purpose int8, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, Message{ContactType: contactType, Contact: contact, Purpose: purpose, Code: code})
	return s.Err
}

// Sent 返回收到的所有发送的副本，按先后顺序。
func (s *Sender) Sent() []Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sent)
}

// LastCode 返回最近一次收到的验证码的原文，一次都没收到时是空串。
func (s *Sender) LastCode() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.sent) == 0 {
		return ""
	}
	return s.sent[len(s.sent)-1].Code
}
