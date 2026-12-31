package iauth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestPasswordScheduling 检查请求与计算的名额互不占用，等待取消后能继续工作。
func TestPasswordScheduling(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	var release []func()
	for range cap(passwordSlots) {
		done, err := AcquirePasswordSlot(ctx)
		require.NoError(t, err)
		release = append(release, done)
	}
	defer func() {
		for _, done := range release {
			done()
		}
	}()
	exit, err := AcquirePasswordRequest(ctx)
	require.NoError(t, err)
	defer exit()
	wait, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { _, err := HashPasswordContext(wait, "test-password"); done <- err }()
	stop()
	require.ErrorIs(t, <-done, context.Canceled)
	_, err = CheckPasswordContext(wait, "", "test-password")
	require.ErrorIs(t, err, context.Canceled)
	release[0]()
	release = release[1:]
	hash, err := HashPasswordContext(ctx, "test-password")
	require.NoError(t, err)
	matched, err := CheckPasswordContext(ctx, hash, "test-password")
	require.NoError(t, err)
	require.True(t, matched)
}
