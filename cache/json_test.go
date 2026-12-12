package cache_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/cache"
	"github.com/qq1060656096/drugox/cache/memory"
)

type user struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// newBin 返回一个 memory 驱动的 bin，scope 为空表示 global。
func newBin(t *testing.T, scope string) cache.Cache {
	t.Helper()
	m := newManager(t, cache.Config{Bins: map[string]cache.BinConfig{"b": {Driver: memory.Name, Scope: scope}}})
	return m.MustBin("b")
}

func TestJSON(t *testing.T) {
	ctx := context.Background()
	c := newBin(t, "")

	_, err := cache.GetJSON[user](ctx, c, "u")
	require.ErrorIs(t, err, cache.ErrMiss)

	want := user{ID: 1, Name: "Alice"}
	require.NoError(t, cache.SetJSON(ctx, c, "u", want, 0))
	raw, err := c.Get(ctx, "u")
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":1,"name":"Alice"}`, string(raw))
	got, err := cache.GetJSON[user](ctx, c, "u")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	require.NoError(t, c.Set(ctx, "bad", []byte("not json"), 0))
	got, err = cache.GetJSON[user](ctx, c, "bad")
	assert.ErrorContains(t, err, `cache: decode "bad": `)
	assert.Zero(t, got)

	assert.ErrorContains(t, cache.SetJSON(ctx, c, "nan", math.NaN(), 0), `cache: encode "nan": `)
}

func TestRemember(t *testing.T) {
	errLoad := errors.New("load failed")
	cached := user{ID: 1, Name: "cached"}
	loaded := user{ID: 1, Name: "loaded"}
	tests := []struct {
		name       string
		scope      string
		seed       []byte // 预先写入 key 的原始值，nil 表示不写
		fnErr      error  // fn 返回的错误
		want       user
		wantErr    error
		wantCalls  int
		wantCached any // 之后缓存里的值，nil 表示没有
	}{
		{name: "calls fn and stores the result on a miss", want: loaded, wantCalls: 1, wantCached: loaded},
		{name: "does not call fn on a hit", seed: []byte(`{"id":1,"name":"cached"}`), want: cached, wantCalls: 0, wantCached: cached},
		{name: "does not store when fn fails", fnErr: errLoad, wantErr: errLoad, wantCalls: 1},
		{name: "recomputes and overwrites stale data that cannot be decoded", seed: []byte(`{"id":"x"}`), want: loaded, wantCalls: 1, wantCached: loaded},
		{name: "does not call fn when reading the cache fails", scope: cache.ScopeTenant, wantErr: cache.ErrNoTenant, wantCalls: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c := newBin(t, tt.scope)
			if tt.seed != nil {
				require.NoError(t, c.Set(ctx, "u", tt.seed, 0))
			}
			calls := 0
			got, err := cache.Remember(ctx, c, "u", time.Minute, func(context.Context) (user, error) {
				calls++
				return loaded, tt.fnErr
			})
			assert.Equal(t, tt.wantCalls, calls, "number of fn calls")
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Zero(t, got)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}

			if tt.scope == cache.ScopeTenant {
				return
			}
			v, err := cache.GetJSON[user](ctx, c, "u")
			if tt.wantCached == nil {
				assert.ErrorIs(t, err, cache.ErrMiss)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantCached, v)
		})
	}
}

// TestRememberSetError 验证 fn 的结果编码不了时返回零值和错误，写缓存失败时返回 fn 的结果和写入的错误。
func TestRememberSetError(t *testing.T) {
	ctx := context.Background()
	got, err := cache.Remember(ctx, newBin(t, ""), "nan", 0, func(context.Context) (float64, error) {
		return math.NaN(), nil
	})
	require.ErrorContains(t, err, `cache: encode "nan": `)
	assert.Zero(t, got)

	m := newManager(t, cache.Config{Bins: map[string]cache.BinConfig{
		"b": {Driver: spyDriver, Options: map[string]any{"fail_set": true}},
	}})
	u, err := cache.Remember(ctx, m.MustBin("b"), "u", 0, func(context.Context) (user, error) {
		return user{ID: 1, Name: "Alice"}, nil
	})
	require.ErrorIs(t, err, errSet)
	assert.Equal(t, user{ID: 1, Name: "Alice"}, u)
}

// TestMultiJSON 验证批量 JSON 辅助函数：解码不了的当作没命中，每项的 TTL 生效，任何一项编码失败时一项都不写。
func TestMultiJSON(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newBin(t, "")

		got, err := cache.GetMultiJSON[user](ctx, c, "u1", "u2")
		require.NoError(t, err)
		assert.Empty(t, got)

		u1, u2, u3 := user{ID: 1, Name: "a"}, user{ID: 2, Name: "b"}, user{ID: 3, Name: "c"}
		require.NoError(t, cache.SetMultiJSON(ctx, c, map[string]cache.JSONItem[user]{
			"u1": {Value: u1},
			"u2": {Value: u2, TTL: time.Minute},
		}))
		require.NoError(t, cache.SetMultiTTLJSON(ctx, c, map[string]user{"u3": u3}, 2*time.Minute))
		require.NoError(t, c.Set(ctx, "bad", []byte(`{"id":"x"}`), 0))
		raw, err := c.Get(ctx, "u1")
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":1,"name":"a"}`, string(raw))

		all := []string{"u1", "u2", "u3", "bad", "missing"}
		got, err = cache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1, "u2": u2, "u3": u3}, got, "undecodable values count as misses")

		time.Sleep(time.Minute)
		got, err = cache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1, "u3": u3}, got, "u2 expires by its own TTL")
		time.Sleep(time.Minute)
		got, err = cache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1}, got, "u3 expires by the batch ttl")

		err = cache.SetMultiTTLJSON(ctx, c, map[string]float64{"ok": 1, "nan": math.NaN()}, 0)
		require.ErrorContains(t, err, `cache: encode "nan": `)
		err = cache.SetMultiJSON(ctx, c, map[string]cache.JSONItem[float64]{"ok": {Value: 1}, "nan": {Value: math.NaN()}})
		require.ErrorContains(t, err, `cache: encode "nan": `)
		_, err = c.Get(ctx, "ok")
		assert.ErrorIs(t, err, cache.ErrMiss, "nothing is written when encoding fails")

		_, err = cache.GetMultiJSON[user](ctx, newBin(t, cache.ScopeTenant), "u1")
		assert.ErrorIs(t, err, cache.ErrNoTenant)
	})
}

// TestRememberTTL 验证 Remember 写入的值按 ttl 过期，过期后重新调用 fn。
func TestRememberTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		c := newBin(t, "")
		calls := 0
		fn := func(context.Context) (int, error) {
			calls++
			return calls, nil
		}
		for _, step := range []struct {
			sleep time.Duration
			want  int
		}{
			{sleep: 0, want: 1},
			{sleep: 59 * time.Second, want: 1},
			{sleep: time.Second, want: 2},
		} {
			time.Sleep(step.sleep)
			got, err := cache.Remember(ctx, c, "n", time.Minute, fn)
			require.NoError(t, err)
			assert.Equal(t, step.want, got)
		}
	})
}
