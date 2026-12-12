package mqueue_test

import (
	"testing"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
)

// TestConformanceMemory 在测试用的 memory 驱动上跑一致性测试，验证 mqueue 自己的处理逻辑（分区、提交、重试、死信）。
func TestConformanceMemory(t *testing.T) {
	mqueuetest.Run(t, mqueuetest.Backend{
		Driver:  mqueuetest.MemoryDriver,
		Options: func(t *testing.T) map[string]any { return map[string]any{"store": t.Name()} },
	})
}
