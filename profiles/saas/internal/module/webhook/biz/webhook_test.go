package biz_test

import (
	"bytes"
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz/biztest"
)

func TestReceive(t *testing.T) {
	q := &biztest.Queue{}
	uc := biz.NewWebhookUsecase(q, slog.New(slog.DiscardHandler))
	ev := biz.Event{Source: "github", Body: []byte("not json")}

	r, err := uc.Receive(context.Background(), ev)
	require.NoError(t, err)
	assert.Equal(t, biz.Receipt{Partition: 0, Position: "0"}, r)
	assert.Equal(t, []biz.Event{ev}, q.Events(), "the body is published as is, without checking it")

	q.Fail = true
	_, err = uc.Receive(context.Background(), ev)
	require.ErrorIs(t, err, biztest.ErrQueue)
}

func TestProcess(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr error
	}{
		{name: "object", body: `{"action":"opened"}`},
		{name: "array", body: `[1,2]`},
		{name: "not json", body: "a=1", wantErr: biz.ErrInvalidBody},
		{name: "empty", body: "", wantErr: biz.ErrInvalidBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			uc := biz.NewWebhookUsecase(&biztest.Queue{}, slog.New(slog.NewTextHandler(&logs, nil)))

			err := uc.Process(context.Background(), biz.Event{Source: "github", Body: []byte(tt.body)})
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Empty(t, logs.String(), "nothing is logged")
				return
			}
			require.NoError(t, err)
			assert.Contains(t, logs.String(), `msg="webhook processed" source=github bytes=`)
		})
	}
}
