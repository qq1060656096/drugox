package biz

import (
	"math"
	"testing"

	"github.com/stretchr/testify/require"
)

// TestCheckVector 锁定向量契约，避免错误模型的结果进入检索空间。
func TestCheckVector(t *testing.T) {
	for _, tc := range []struct {
		name  string
		n     int
		first float32
		valid bool
	}{
		{"valid negative component", Dimensions, -1, true},
		{"wrong dimensions", 3, 1, false},
		{"zero norm", Dimensions, 0, false},
		{"not a number", Dimensions, float32(math.NaN()), false},
		{"infinity", Dimensions, float32(math.Inf(1)), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := make([]float32, tc.n)
			v[0] = tc.first
			err := CheckVector(v)
			if tc.valid {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
			}
		})
	}
}
