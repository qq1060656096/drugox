package mredis_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mredis"
)

// deadAddr 指向一个没有服务的端口，单元测试不会真正连上 Redis。
const deadAddr = "127.0.0.1:1"

// newManager 创建 Manager，测试结束时关闭。
func newManager(t *testing.T, cfg mredis.Config) *mredis.Manager {
	t.Helper()
	m, err := mredis.New(cfg)
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	return m
}
