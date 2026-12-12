package service

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz/biztest"
)

// fieldNames 返回 err（*mvalid.Error）里出错的字段名，err 不是校验错误时测试失败。
func fieldNames(t *testing.T, err error) []string {
	t.Helper()
	ve, ok := errors.AsType[*mvalid.Error](err)
	require.True(t, ok, "want *mvalid.Error, got %v", err)
	var names []string
	for _, f := range ve.Fields {
		names = append(names, f.Field)
	}
	return names
}

func TestSend(t *testing.T) {
	tests := []struct {
		name    string
		in      SendInput
		fail    bool
		fields  []string // 校验失败时出错的字段
		wantErr error
	}{
		{name: "ok", in: SendInput{To: "gopher@example.com", Subject: "Hello", Body: "Hi"}},
		{name: "body is optional", in: SendInput{To: "gopher@example.com", Subject: "Hello"}},
		{name: "missing fields", in: SendInput{}, fields: []string{"to", "subject"}},
		{name: "invalid address", in: SendInput{To: "gopher", Subject: "Hello"}, fields: []string{"to"}},
		{name: "subject too long", in: SendInput{To: "gopher@example.com", Subject: strings.Repeat("s", 201)}, fields: []string{"subject"}},
		{name: "queue fails", in: SendInput{To: "gopher@example.com", Subject: "Hello"}, fail: true, wantErr: biztest.ErrQueue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &biztest.Queue{Fail: tt.fail}
			out, err := NewMailService(biz.NewMailUsecase(q, &biztest.Mailer{})).Send(context.Background(), tt.in)
			switch {
			case tt.fields != nil:
				assert.Equal(t, tt.fields, fieldNames(t, err))
				assert.Empty(t, q.Mails(), "nothing is queued")
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, SendOutput{Partition: 0, Position: "0"}, out)
				assert.Equal(t, []biz.Mail{{To: tt.in.To, Subject: tt.in.Subject, Body: tt.in.Body}}, q.Mails())
			}
		})
	}
}

func TestDeliver(t *testing.T) {
	tests := []struct {
		name    string
		in      DeliverInput
		fail    bool
		fields  []string
		wantErr error
	}{
		{name: "ok", in: DeliverInput{ID: "mail_send-0-0", To: "gopher@example.com", Subject: "Hello", Body: "Hi"}},
		{name: "invalid address", in: DeliverInput{ID: "mail_send-0-1", To: "gopher", Subject: "Hello"}, fields: []string{"to"}},
		{name: "mailer fails", in: DeliverInput{ID: "mail_send-0-2", To: "gopher@example.com", Subject: "Hello"}, fail: true, wantErr: biztest.ErrMailer},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mailer := &biztest.Mailer{Fail: tt.fail}
			err := NewMailService(biz.NewMailUsecase(&biztest.Queue{}, mailer)).Deliver(context.Background(), tt.in)
			switch {
			case tt.fields != nil:
				assert.Equal(t, tt.fields, fieldNames(t, err))
				assert.Empty(t, mailer.Sent(), "nothing is sent")
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, []biz.Mail{{ID: tt.in.ID, To: tt.in.To, Subject: tt.in.Subject, Body: tt.in.Body}}, mailer.Sent())
			}
		})
	}
}
