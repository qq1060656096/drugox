package mcache

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"
)

// TestBinLoadKeyPrefixError 验证 load 取不到 key 前缀（ctx 里没有合法的租户 ID）时直接返回错误，不调用 fn。
//
// Remember 先调用 Get，同一个 ctx 在 Get 里就已经出错返回，走不到 load，所以这里直接调用 load。
func TestBinLoadKeyPrefixError(t *testing.T) {
	tests := []struct {
		name    string
		ctx     context.Context
		wantIs  error
		wantErr string
	}{
		{name: "no tenant ID", ctx: context.Background(), wantIs: ErrNoTenant, wantErr: "mcache: tenant id not in context"},
		{name: "tenant ID contains a colon", ctx: mtenant.WithID(context.Background(), "a:b"), wantErr: `mcache: mtenant: invalid id "a:b"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 出错时不会访问 Store，所以不需要 Store
			b := newBin("p", "b", BinConfig{Scope: ScopeTenant}, nil)
			called := false
			got, err := b.load(tt.ctx, "k", func(context.Context) ([]byte, error) {
				called = true
				return []byte("v"), nil
			})
			require.EqualError(t, err, tt.wantErr)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			}
			assert.Nil(t, got)
			assert.False(t, called, "fn should not be called")
		})
	}
}
