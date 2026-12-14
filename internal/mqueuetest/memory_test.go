package mqueuetest_test

import (
	"testing"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
)

func TestMemoryConformance(t *testing.T) {
	mqueuetest.Run(t, mqueuetest.Backend{
		Driver: mqueuetest.MemoryDriver,
		Connection: func(t *testing.T) map[string]any {
			return map[string]any{"store": t.Name()}
		},
	})
}
