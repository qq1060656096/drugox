package ollama

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestTimeout 慢服务必须在截止时间退出，不使用生产模型。
func TestTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer srv.Close()
	defer close(release)
	c, err := New(srv.URL, "embed", "chat", 40*time.Millisecond)
	require.NoError(t, err)
	_, err = c.Embed(t.Context(), []string{"test"})
	require.ErrorIs(t, err, context.DeadlineExceeded)
}
