package mcache_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/memory"
	"github.com/qq1060656096/drugox/mtenant"
)

// ctxWithTenant 返回带租户 ID 的 ctx，id 为空时不带。
func ctxWithTenant(id string) context.Context {
	ctx := context.Background()
	if id != "" {
		ctx = mtenant.WithID(ctx, id)
	}
	return ctx
}

// assertKeys 检查 Store 里有 present 里的完整 key、没有 absent 里的完整 key。
func assertKeys(t *testing.T, s *memory.Store, present, absent []string) {
	t.Helper()
	ctx := context.Background()
	for _, k := range present {
		_, err := s.Get(ctx, k)
		assert.NoError(t, err, "should have %s", k)
	}
	for _, k := range absent {
		_, err := s.Get(ctx, k)
		assert.ErrorIs(t, err, mcache.ErrMiss, "should not have %s", k)
	}
}

// TestBinKey 验证 Store 里的完整 key：global 是 <prefix>:<bin>:<key>，tenant 是 <prefix>:<bin>:t:<租户ID>:<key>。
func TestBinKey(t *testing.T) {
	tests := []struct {
		name   string
		prefix string
		scope  string
		tenant string // ctx 里的租户 ID，为空表示没有
		want   string // Store 里的完整 key
	}{
		{name: "global by default", prefix: "myshop", want: "myshop:pages:k"},
		{name: "global explicit", prefix: "myshop", scope: mcache.ScopeGlobal, want: "myshop:pages:k"},
		{name: "global ignores tenant ID", prefix: "myshop", tenant: "t1", want: "myshop:pages:k"},
		{name: "tenant", prefix: "myshop", scope: mcache.ScopeTenant, tenant: "t1", want: "myshop:pages:t:t1:k"},
		{name: "empty prefix", want: "pages:k"},
		{name: "tenant with empty prefix", scope: mcache.ScopeTenant, tenant: "Shop_2-b", want: "pages:t:Shop_2-b:k"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newManager(t, mcache.Config{Prefix: tt.prefix, Bins: map[string]mcache.BinConfig{"pages": sharedBin(t, tt.scope)}})
			c := m.MustBin("pages")
			ctx := ctxWithTenant(tt.tenant)

			require.NoError(t, c.Set(ctx, "k", []byte("v"), 0))
			s := sharedStore(t)
			assert.Equal(t, 1, s.Len())
			got, err := s.Get(context.Background(), tt.want)
			require.NoError(t, err)
			assert.Equal(t, "v", string(got))

			got, err = c.Get(ctx, "k")
			require.NoError(t, err)
			assert.Equal(t, "v", string(got))
		})
	}
}

// TestBinTenantRequired 验证按租户隔离的 bin 在 ctx 里没有合法租户 ID 时报错，不会读写全局 key。
func TestBinTenantRequired(t *testing.T) {
	ops := []struct {
		name string
		do   func(ctx context.Context, c mcache.Cache) error
	}{
		{name: "Get", do: func(ctx context.Context, c mcache.Cache) error { _, err := c.Get(ctx, "k"); return err }},
		{name: "GetMulti", do: func(ctx context.Context, c mcache.Cache) error { _, err := c.GetMulti(ctx, "k"); return err }},
		{name: "GetMulti without keys", do: func(ctx context.Context, c mcache.Cache) error { _, err := c.GetMulti(ctx); return err }},
		{name: "Set", do: func(ctx context.Context, c mcache.Cache) error { return c.Set(ctx, "k", []byte("v"), 0) }},
		{name: "SetMulti", do: func(ctx context.Context, c mcache.Cache) error {
			return c.SetMulti(ctx, map[string]mcache.Item{"k": {Value: []byte("v")}})
		}},
		{name: "SetMulti without keys", do: func(ctx context.Context, c mcache.Cache) error { return c.SetMulti(ctx, nil) }},
		{name: "SetMultiTTL", do: func(ctx context.Context, c mcache.Cache) error {
			return c.SetMultiTTL(ctx, map[string][]byte{"k": []byte("v")}, 0)
		}},
		{name: "Remember", do: func(ctx context.Context, c mcache.Cache) error {
			_, err := mcache.Remember(ctx, c, "k", 0, func(context.Context) (int, error) { return 1, nil })
			return err
		}},
		{name: "Delete", do: func(ctx context.Context, c mcache.Cache) error { return c.Delete(ctx, "k") }},
		{name: "Delete without keys", do: func(ctx context.Context, c mcache.Cache) error { return c.Delete(ctx) }},
		{name: "DeleteAll", do: func(ctx context.Context, c mcache.Cache) error { return c.DeleteAll(ctx) }},
	}
	tenants := []struct {
		name    string
		ctx     context.Context
		wantIs  error
		wantErr string
	}{
		{name: "no tenant ID", ctx: context.Background(), wantIs: mcache.ErrNoTenant, wantErr: "mcache: tenant id not in context"},
		{name: "empty tenant ID", ctx: mtenant.WithID(context.Background(), ""), wantIs: mcache.ErrNoTenant, wantErr: "mcache: tenant id not in context"},
		{name: "tenant ID contains a colon", ctx: mtenant.WithID(context.Background(), "a:b"), wantErr: `mcache: mtenant: invalid id "a:b"`},
	}
	for _, tn := range tenants {
		for _, op := range ops {
			t.Run(tn.name+"/"+op.name, func(t *testing.T) {
				m := newManager(t, mcache.Config{Prefix: "p", Bins: map[string]mcache.BinConfig{"b": sharedBin(t, mcache.ScopeTenant)}})
				err := op.do(tn.ctx, m.MustBin("b"))
				require.EqualError(t, err, tn.wantErr)
				if tn.wantIs != nil {
					assert.ErrorIs(t, err, tn.wantIs)
				}
				assert.Zero(t, sharedStore(t).Len(), "should not write any key")
			})
		}
	}
}

// TestBinTenantIsolation 验证不同租户的同名 key 互不可见。
func TestBinTenantIsolation(t *testing.T) {
	m := newManager(t, mcache.Config{Prefix: "p", Bins: map[string]mcache.BinConfig{"b": sharedBin(t, mcache.ScopeTenant)}})
	c := m.MustBin("b")
	t1, t2 := ctxWithTenant("t1"), ctxWithTenant("t2")

	require.NoError(t, c.Set(t1, "k", []byte("v1"), 0))
	_, err := c.Get(t2, "k")
	require.ErrorIs(t, err, mcache.ErrMiss, "t2 should not see t1's data")

	require.NoError(t, c.Set(t2, "k", []byte("v2"), 0))
	for ctx, want := range map[context.Context]string{t1: "v1", t2: "v2"} {
		got, err := c.Get(ctx, "k")
		require.NoError(t, err)
		assert.Equal(t, want, string(got))
	}
}

// TestBinTTL 用 memory 驱动和 synctest 的假时钟验证默认过期时间和过期。
func TestBinTTL(t *testing.T) {
	tests := []struct {
		name   string
		binTTL time.Duration // bin 的默认过期时间
		ttl    time.Duration // Set 的 ttl
		want   time.Duration // 实际的过期时间，0 表示不过期
	}{
		{name: "ttl 0 uses the bin default", binTTL: time.Hour, ttl: 0, want: time.Hour},
		{name: "explicit ttl", binTTL: time.Hour, ttl: 10 * time.Second, want: 10 * time.Second},
		{name: "negative ttl never expires", binTTL: time.Hour, ttl: -1, want: 0},
		{name: "bin default 0 never expires", binTTL: 0, ttl: 0, want: 0},
		{name: "explicit ttl with bin default 0", binTTL: 0, ttl: time.Minute, want: time.Minute},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{"b": {Driver: memory.Name, TTL: tt.binTTL}}})
				c := m.MustBin("b")
				ctx := context.Background()
				require.NoError(t, c.Set(ctx, "k", []byte("v"), tt.ttl))

				if tt.want == 0 {
					time.Sleep(100 * 365 * 24 * time.Hour)
					_, err := c.Get(ctx, "k")
					assert.NoError(t, err, "should not expire")
					return
				}
				time.Sleep(tt.want - time.Nanosecond)
				_, err := c.Get(ctx, "k")
				require.NoError(t, err, "not expired yet")
				time.Sleep(time.Nanosecond)
				_, err = c.Get(ctx, "k")
				assert.ErrorIs(t, err, mcache.ErrMiss, "should have expired")
			})
		})
	}
}

// TestBinMulti 验证批量读写：Store 里是完整 key，结果里是不带前缀的 key，不同租户互不可见。
func TestBinMulti(t *testing.T) {
	m := newManager(t, mcache.Config{Prefix: "p", Bins: map[string]mcache.BinConfig{
		"g": sharedBin(t, mcache.ScopeGlobal),
		"t": sharedBin(t, mcache.ScopeTenant),
	}})
	g, tb := m.MustBin("g"), m.MustBin("t")
	ctx, t1, t2 := context.Background(), ctxWithTenant("t1"), ctxWithTenant("t2")
	s := sharedStore(t)

	got, err := g.GetMulti(ctx, "a", "b")
	require.NoError(t, err)
	assert.NotNil(t, got, "returns an empty map, not nil, when nothing is found")
	assert.Empty(t, got)
	got, err = g.GetMulti(ctx)
	require.NoError(t, err)
	assert.NotNil(t, got, "returns an empty map when there are no keys")
	require.NoError(t, g.SetMulti(ctx, nil))
	require.NoError(t, tb.SetMultiTTL(t1, map[string][]byte{}, 0))
	assert.Zero(t, s.Len(), "writing no items should not touch the store")

	require.NoError(t, g.SetMulti(ctx, map[string]mcache.Item{"a": {Value: []byte("1")}, "b": {Value: []byte("2")}}))
	require.NoError(t, g.SetMultiTTL(ctx, map[string][]byte{"c": []byte("3")}, 0))
	require.NoError(t, tb.SetMultiTTL(t1, map[string][]byte{"a": []byte("t1")}, 0))
	require.NoError(t, tb.SetMulti(t2, map[string]mcache.Item{"a": {Value: []byte("t2")}}))
	assertKeys(t, s, []string{"p:g:a", "p:g:b", "p:g:c", "p:t:t:t1:a", "p:t:t:t2:a"}, nil)
	assert.Equal(t, 5, s.Len())

	got, err = g.GetMulti(ctx, "a", "missing", "c")
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"a": []byte("1"), "c": []byte("3")}, got)
	got["x"] = []byte("can be added to the result directly")

	for c, want := range map[context.Context]string{t1: "t1", t2: "t2"} {
		got, err := tb.GetMulti(c, "a", "b")
		require.NoError(t, err)
		assert.Equal(t, map[string][]byte{"a": []byte(want)}, got)
	}
	got, err = tb.GetMulti(ctxWithTenant("t3"), "a")
	require.NoError(t, err)
	assert.Empty(t, got, "t3 should not see other tenants' data")
}

// TestBinMultiTTL 用 memory 驱动和 synctest 的假时钟验证 SetMulti 每项的 TTL 和 SetMultiTTL 的 ttl：
// 0 用 bin 的默认值，小于 0 不过期。
func TestBinMultiTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{"b": {Driver: memory.Name, TTL: time.Hour}}})
		c := m.MustBin("b")
		ctx := context.Background()
		require.NoError(t, c.SetMulti(ctx, map[string]mcache.Item{
			"default": {Value: []byte("v")},
			"ten":     {Value: []byte("v"), TTL: 10 * time.Second},
			"forever": {Value: []byte("v"), TTL: -1},
		}))
		require.NoError(t, c.SetMultiTTL(ctx, map[string][]byte{"batch_default": []byte("v")}, 0))
		require.NoError(t, c.SetMultiTTL(ctx, map[string][]byte{"batch_minute": []byte("v")}, time.Minute))
		require.NoError(t, c.SetMultiTTL(ctx, map[string][]byte{"batch_forever": []byte("v")}, -1))
		all := []string{"default", "ten", "forever", "batch_default", "batch_minute", "batch_forever"}

		alive := func() []string {
			got, err := c.GetMulti(ctx, all...)
			require.NoError(t, err)
			var keys []string
			for _, k := range all {
				if _, ok := got[k]; ok {
					keys = append(keys, k)
				}
			}
			return keys
		}
		assert.Equal(t, all, alive())
		time.Sleep(10 * time.Second)
		assert.Equal(t, []string{"default", "forever", "batch_default", "batch_minute", "batch_forever"}, alive())
		time.Sleep(50 * time.Second)
		assert.Equal(t, []string{"default", "forever", "batch_default", "batch_forever"}, alive())
		time.Sleep(time.Hour)
		assert.Equal(t, []string{"forever", "batch_forever"}, alive())
	})
}

func TestBinDelete(t *testing.T) {
	m := newManager(t, mcache.Config{Prefix: "p", Bins: map[string]mcache.BinConfig{
		"g": sharedBin(t, mcache.ScopeGlobal),
		"t": sharedBin(t, mcache.ScopeTenant),
	}})
	g, tb := m.MustBin("g"), m.MustBin("t")
	ctx, t1, t2 := context.Background(), ctxWithTenant("t1"), ctxWithTenant("t2")
	for _, k := range []string{"a", "b", "c"} {
		require.NoError(t, g.Set(ctx, k, []byte(k), 0))
	}
	require.NoError(t, tb.Set(t1, "a", []byte("a"), 0))
	require.NoError(t, tb.Set(t2, "a", []byte("a"), 0))

	require.NoError(t, g.Delete(ctx, "a", "b", "missing"), "missing keys are ignored")
	require.NoError(t, g.Delete(ctx), "does nothing when there are no keys")
	require.NoError(t, tb.Delete(t1, "a"))

	assertKeys(t, sharedStore(t),
		[]string{"p:g:c", "p:t:t:t2:a"},
		[]string{"p:g:a", "p:g:b", "p:t:t:t1:a"},
	)
}

// TestBinDeleteAll 验证 DeleteAll 只删除本 bin 的 key，按租户隔离的 bin 只删除当前租户的 key。
// 所有 bin 共用一个 Store，并且有名字是前缀关系的 bin（page 和 page_v2）。
func TestBinDeleteAll(t *testing.T) {
	m := newManager(t, mcache.Config{Prefix: "p", Bins: map[string]mcache.BinConfig{
		"page":    sharedBin(t, mcache.ScopeGlobal),
		"page_v2": sharedBin(t, mcache.ScopeGlobal),
		"tn":      sharedBin(t, mcache.ScopeTenant),
	}})
	page, pageV2, tn := m.MustBin("page"), m.MustBin("page_v2"), m.MustBin("tn")
	ctx, t1, t2, t10 := context.Background(), ctxWithTenant("t1"), ctxWithTenant("t2"), ctxWithTenant("t10")
	for _, k := range []string{"k1", "k2"} {
		require.NoError(t, page.Set(ctx, k, []byte(k), 0))
		require.NoError(t, pageV2.Set(ctx, k, []byte(k), 0))
		for _, c := range []context.Context{t1, t2, t10} {
			require.NoError(t, tn.Set(c, k, []byte(k), 0))
		}
	}
	s := sharedStore(t)

	require.NoError(t, page.DeleteAll(ctx))
	assertKeys(t, s,
		[]string{"p:page_v2:k1", "p:page_v2:k2", "p:tn:t:t1:k1", "p:tn:t:t2:k1", "p:tn:t:t10:k1"},
		[]string{"p:page:k1", "p:page:k2"},
	)

	require.NoError(t, tn.DeleteAll(t1))
	assertKeys(t, s,
		[]string{"p:page_v2:k1", "p:tn:t:t2:k1", "p:tn:t:t2:k2", "p:tn:t:t10:k1", "p:tn:t:t10:k2"},
		[]string{"p:tn:t:t1:k1", "p:tn:t:t1:k2"},
	)
	assert.Equal(t, 6, s.Len())
}

// TestBinGetMultiStoreError 验证 Store 批量读取出错时 GetMulti 原样返回错误，不返回部分结果。
func TestBinGetMultiStoreError(t *testing.T) {
	m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{
		"b": {Driver: spyDriver, Options: map[string]any{"fail_get": true}},
	}})
	got, err := m.MustBin("b").GetMulti(context.Background(), "a", "b")
	require.ErrorIs(t, err, errGet)
	assert.Nil(t, got)
}
