package null_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/null"
	"github.com/qq1060656096/drugox/mtenant"
)

func TestStore(t *testing.T) {
	ctx := context.Background()
	var s null.Store // 零值可用

	require.NoError(t, s.Set(ctx, "k", []byte("v"), time.Hour))
	require.NoError(t, s.SetMulti(ctx, map[string]mcache.Item{"a": {Value: []byte("1")}}))
	_, err := s.Get(ctx, "k")
	assert.ErrorIs(t, err, mcache.ErrMiss, "still unreadable after writing")
	got, err := s.GetMulti(ctx, "k", "a")
	require.NoError(t, err)
	assert.Empty(t, got)
	assert.NoError(t, s.Delete(ctx, "k"))
	assert.NoError(t, s.DeletePrefix(ctx, ""))
	assert.NoError(t, s.Close())
}

// TestDriver 验证通过 mcache.New 使用 null 驱动：不接受参数，bin 读永远没命中，Remember 每次都调用 fn。
func TestDriver(t *testing.T) {
	_, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
		"default": {Driver: null.Name, Options: map[string]any{"connection": "default"}},
	}}, mcache.Env{})
	require.ErrorContains(t, err, "mcache: open bin default: decode options: ", "accepts no options")

	m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
		"default": {Driver: null.Name, TTL: time.Hour},
		"tn":      {Driver: null.Name, Scope: mcache.ScopeTenant},
	}}, mcache.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { _ = m.Close() })
	ctx := context.Background()
	c := m.MustBin("default")

	require.NoError(t, c.Set(ctx, "k", []byte("v"), 0))
	_, err = c.Get(ctx, "k")
	require.ErrorIs(t, err, mcache.ErrMiss)
	got, err := c.GetMulti(ctx, "k")
	require.NoError(t, err)
	assert.NotNil(t, got, "the map returned by the bin's GetMulti is not nil")
	assert.Empty(t, got)

	calls := 0
	for range 2 {
		v, err := mcache.Remember(ctx, c, "n", 0, func(context.Context) (int, error) {
			calls++
			return calls, nil
		})
		require.NoError(t, err)
		assert.Equal(t, calls, v)
	}
	assert.Equal(t, 2, calls, "fn is called every time")

	tn := m.MustBin("tn")
	_, err = tn.Get(ctx, "k")
	require.ErrorIs(t, err, mcache.ErrNoTenant, "a tenant-scoped bin still requires a tenant ID")
	_, err = tn.Get(mtenant.WithID(ctx, "t1"), "k")
	assert.ErrorIs(t, err, mcache.ErrMiss)
}
