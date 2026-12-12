package service

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz/biztest"
)

// newService 用内存里的队列 q 组装 usecase 和 service。
func newService(q *biztest.Queue) *WebhookService {
	return NewWebhookService(biz.NewWebhookUsecase(q, slog.New(slog.DiscardHandler)))
}

func TestReceive(t *testing.T) {
	tests := []struct {
		name     string
		in       ReceiveInput
		fail     bool
		want     ReceiveOutput
		fieldErr string // 校验失败时出错的字段
		wantErr  error
	}{
		{name: "ok", in: ReceiveInput{Source: "github", Body: []byte("{}")}, want: ReceiveOutput{Partition: 0, Position: "0"}},
		{name: "source missing", in: ReceiveInput{Body: []byte("{}")}, fieldErr: "source"},
		{name: "source too long", in: ReceiveInput{Source: strings.Repeat("s", 65), Body: []byte("{}")}, fieldErr: "source"},
		{name: "queue fails", in: ReceiveInput{Source: "github", Body: []byte("{}")}, fail: true, wantErr: biztest.ErrQueue},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			q := &biztest.Queue{Fail: tt.fail}
			out, err := newService(q).Receive(context.Background(), tt.in)
			switch {
			case tt.fieldErr != "":
				ve, ok := errors.AsType[*mvalid.Error](err)
				require.True(t, ok, "want *mvalid.Error, got %v", err)
				require.Len(t, ve.Fields, 1)
				assert.Equal(t, tt.fieldErr, ve.Fields[0].Field)
				assert.Empty(t, q.Events(), "nothing is published")
			case tt.wantErr != nil:
				require.ErrorIs(t, err, tt.wantErr)
			default:
				require.NoError(t, err)
				assert.Equal(t, tt.want, out)
				assert.Equal(t, []biz.Event{{Source: tt.in.Source, Body: tt.in.Body}}, q.Events())
			}
		})
	}
}

func TestProcess(t *testing.T) {
	svc := newService(&biztest.Queue{})
	require.NoError(t, svc.Process(context.Background(), ProcessInput{Source: "github", Body: []byte(`{"a":1}`)}))
	require.ErrorIs(t, svc.Process(context.Background(), ProcessInput{Source: "github", Body: []byte("a=1")}), biz.ErrInvalidBody)
}
