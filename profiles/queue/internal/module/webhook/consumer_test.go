package webhook

import (
	"bytes"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestProcess(t *testing.T) {
	tests := []struct {
		name      string
		value     string
		permanent bool // 为 true 时返回 mqueue.Permanent 的错误，直接进死信
	}{
		{name: "json object", value: `{"action":"opened"}`},
		{name: "json array", value: `[1,2]`},
		{name: "not json", value: "a=1", permanent: true},
		{name: "empty", value: "", permanent: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			handle := process(slog.New(slog.NewTextHandler(&logs, nil)))
			err := handle(t.Context(), mqueue.Message{Key: "github", Value: []byte(tt.value)})
			if tt.permanent {
				require.ErrorIs(t, err, errNotJSON)
				assert.True(t, mqueue.IsPermanent(err))
				assert.Empty(t, logs.String())
				return
			}
			require.NoError(t, err)
			assert.Contains(t, logs.String(), `msg="webhook processed" source=github`)
		})
	}
}
