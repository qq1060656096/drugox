package sms

import (
	"context"
	"log/slog"
	"slices"
	"strings"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
)

// logSender 是把验证码打在日志里的 biz.Sender。
type logSender struct {
	logger        *slog.Logger
	overseasCodes []string
}

// NewLog 返回把验证码打在 logger 里的 biz.Sender。overseasCodes 是允许发的境外区号，不带加号，如 "852"、"44"；
// 空表示只给大陆手机号发。
func NewLog(logger *slog.Logger, overseasCodes []string) biz.Sender {
	return &logSender{logger: logger, overseasCodes: slices.Clone(overseasCodes)}
}

// Supports 报告号 contact 发不发得了：大陆手机号都能发，境外手机号的 + 后面以名单里某个区号开头才能发，邮箱发不了短信。
func (s *logSender) Supports(contactType int8, contact string) bool {
	if contactType != icontact.Mobile {
		return false
	}
	if !icontact.IsOverseas(contact) {
		return true
	}
	return slices.ContainsFunc(s.overseasCodes, func(code string) bool {
		// 空的区号不算：不然它会对上所有的号
		return code != "" && strings.HasPrefix(contact, "+"+code)
	})
}

// SendCode 打一条 Info 日志，验证码在属性 code 里。日志的文字和属性的名字不要改：端到端测试按它们从日志里读验证码。
func (s *logSender) SendCode(ctx context.Context, contactType int8, contact string, purpose int8, code string) error {
	s.logger.InfoContext(ctx, "verification code",
		"contact_type", contactType, "contact", contact, "purpose", purpose, "code", code)
	return nil
}
