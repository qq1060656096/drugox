package ilimit

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestSlots 检查等待期间可以取消，成功和取消都不会丢失名额。
func TestSlots(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	s := New(1)
	release, err := s.Acquire(ctx)
	require.NoError(t, err)
	wait, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := s.Acquire(wait); done <- err }()
	stop()
	require.ErrorIs(t, <-done, context.Canceled)
	release()
	_, err = s.Acquire(wait)
	require.ErrorIs(t, err, context.Canceled)
	release, err = s.Acquire(ctx)
	require.NoError(t, err)
	release()
	for range 2 {
		release, err = New(0).Acquire(ctx)
		require.NoError(t, err)
		defer release()
	}
}
