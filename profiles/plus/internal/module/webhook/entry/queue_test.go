package entry

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz/biztest"
	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/service"
)

func TestQueueProcess(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		permanent bool // 返回 mqueue.Permanent：不再重试，直接进死信
	}{
		{name: "object", value: `{"action":"opened"}`},
		{name: "array", value: `[1,2]`},
		{name: "not json", value: "a=1", permanent: true},
		{name: "empty", value: "", permanent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := newService(&biztest.Queue{})
			q := NewQueue(func() *service.WebhookService { return svc })

			msg := mqueue.TopicMessage{
				Message: mqueue.Message{Key: "github", Value: []byte(tt.value)},
				Topic:   "webhook.received", Partition: 0, Offset: 3, Attempt: 1,
			}
			err := q.Process(context.Background(), msg)
			if !tt.permanent {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, biz.ErrInvalidBody)
			assert.True(t, mqueue.IsPermanent(err), "invalid body goes straight to the dead letter topic")
		})
	}
}
