package tenantdb

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mtenant"
)

func TestDatabase(t *testing.T) {
	tests := []struct {
		id   string
		want string // 为空表示 ErrUnknownTenant
	}{
		{id: "1", want: "tenant_1"},
		{id: "acme_2", want: "tenant_acme_2"},
		{id: strings.Repeat("a", 57), want: "tenant_" + strings.Repeat("a", 57)},
		{id: strings.Repeat("a", 58)}, // 库名超过 64 个字符
		{id: ""},
		{id: "Acme"}, // 不转成小写：Acme 和 acme 是两个租户，不能映射到同一个库
		{id: "acme-2"},
		{id: "a.b"},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			got, err := Database(tt.id)
			if tt.want == "" {
				assert.ErrorIs(t, err, ErrUnknownTenant)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestUseWithoutTenant 检查 ctx 里没有租户、租户 ID 不合规时不切库、不调用 fn。切到登记过、没登记的库见集成测试。
func TestUseWithoutTenant(t *testing.T) {
	db := New(nil) // 不会用到 mdb.Manager
	fn := func(*gorm.DB) error {
		t.Error("fn must not be called")
		return nil
	}
	for name, ctx := range map[string]context.Context{
		"no tenant":      t.Context(),
		"invalid tenant": mtenant.WithID(t.Context(), "acme-2"),
	} {
		t.Run(name, func(t *testing.T) {
			assert.ErrorIs(t, db.Use(ctx, fn), ErrUnknownTenant)
		})
	}
}
