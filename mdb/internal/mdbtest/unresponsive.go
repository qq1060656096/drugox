package mdbtest

import (
	"context"
	"io"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
)

// Unresponsive 启动一个接受连接但从不应答的服务，验证开池随 ctx 结束，并断开正在握手的连接。dsn 用服务的地址生成连接串。
func Unresponsive(t *testing.T, driver string, dsn func(addr string) string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer ln.Close()
	disconnected := make(chan struct{})
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		_, _ = io.Copy(io.Discard, c)
		_ = c.Close()
		close(disconnected)
	}()

	m, err := mdb.New(t.Context(), nil, mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	defer m.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err = m.AddConn(ctx, "business", "shop", mdb.ConnConfig{Driver: driver, DSN: dsn(ln.Addr().String())})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.Less(t, time.Since(start), 3*time.Second)
	select {
	case <-disconnected:
	case <-time.After(3 * time.Second):
		t.Fatal("the connection is still open after cancellation")
	}
}
