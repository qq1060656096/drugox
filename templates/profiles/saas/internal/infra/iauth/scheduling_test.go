package iauth

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// TestPasswordRequestLimit 检查单核和多核进程为数据库操作保留的请求数。
func TestPasswordRequestLimit(t *testing.T) {
	require.Equal(t, 2, passwordWriteLimit(1))
	require.Equal(t, 8, passwordWriteLimit(4))
	require.Equal(t, 20, passwordWriteLimit(16))
	require.Equal(t, passwordWriteLimit(cap(passwordSlots)), cap(passwordWrites))
	require.Equal(t, 2*cap(passwordSlots), cap(passwordRequests))
}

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

// TestPasswordRequestQueues 检查写入请求已达上限时登录能使用剩余名额。
func TestPasswordRequestQueues(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range cap(passwordWrites) {
		done, err := AcquirePasswordRequest(ctx)
		require.NoError(t, err)
		t.Cleanup(done)
	}
	for range cap(passwordRequests) - cap(passwordWrites) {
		done, err := AcquireLoginRequest(ctx)
		require.NoError(t, err)
		t.Cleanup(done)
	}
	require.Len(t, passwordRequests, cap(passwordRequests))
	require.Len(t, passwordWrites, cap(passwordWrites))
}

// TestPasswordRequestCanceledBehindLogin 检查写入请求在公共队列里取消时会归还已拿到的名额。
func TestPasswordRequestCanceledBehindLogin(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for range cap(passwordRequests) {
		done, err := AcquireLoginRequest(ctx)
		require.NoError(t, err)
		t.Cleanup(done)
	}
	wait, stop := context.WithCancel(ctx)
	defer stop()
	errs := make(chan error, 1)
	go func() {
		_, err := AcquirePasswordRequest(wait)
		errs <- err
	}()
	require.Eventually(t, func() bool { return len(passwordWrites) == 1 }, time.Second, time.Millisecond)
	stop()
	require.ErrorIs(t, <-errs, context.Canceled)
	require.Empty(t, passwordWrites)
}
