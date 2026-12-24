package sms_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/sms"
)

// TestLogSendCode 检查发一次打一条 Info 日志，文字和属性名是端到端测试读验证码时认的那几个。
func TestLogSendCode(t *testing.T) {
	var buf bytes.Buffer
	sender := sms.NewLog(slog.New(slog.NewJSONHandler(&buf, nil)), nil)
	require.NoError(t, sender.SendCode(t.Context(), icontact.Mobile, "13800000000", biz.PurposeRegister, "012345"))

	var line map[string]any
	require.NoError(t, json.Unmarshal(buf.Bytes(), &line), buf.String())
	delete(line, "time")
	assert.Equal(t, map[string]any{
		"level":        "INFO",
		"msg":          "verification code",
		"contact_type": float64(1),
		"contact":      "13800000000",
		"purpose":      float64(1),
		"code":         "012345", // 是字符串，开头的 0 还在
	}, line)
}

// TestLogSupports 检查大陆手机号都能发，境外手机号的区号在名单里才能发，邮箱不能发。
func TestLogSupports(t *testing.T) {
	const mainland, uk, hongKong = "13800000000", "+447911123456", "+85212345678"
	for _, tt := range []struct {
		name        string
		codes       []string
		contactType int8
		contact     string
		want        bool
	}{
		{"mainland, empty list", nil, icontact.Mobile, mainland, true},
		{"mainland, non-empty list", []string{"44"}, icontact.Mobile, mainland, true},
		{"overseas, empty list", nil, icontact.Mobile, uk, false},
		{"overseas, on the list", []string{"852", "44"}, icontact.Mobile, uk, true},
		{"overseas, not on the list", []string{"44"}, icontact.Mobile, hongKong, false},
		{"overseas, empty code on the list", []string{""}, icontact.Mobile, uk, false},
		{"email", []string{"44"}, icontact.Email, "wang@example.com", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, sms.NewLog(slog.New(slog.DiscardHandler), tt.codes).Supports(tt.contactType, tt.contact))
		})
	}
}
