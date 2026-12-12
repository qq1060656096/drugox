package mcache_test

import (
	"context"
	"errors"
	"math"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/memory"
)

type user struct {
	ID   int    `json:"id"`
	Name string `json:"name"`
}

// newBin 返回一个 memory 驱动的 bin，scope 为空表示 global。
func newBin(t *testing.T, scope string) mcache.Cache {
	t.Helper()
	m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{"b": {Driver: memory.Name, Scope: scope}}})
	return m.MustBin("b")
}

func TestJSON(t *testing.T) {
	ctx := context.Background()
	c := newBin(t, "")

	_, err := mcache.GetJSON[user](ctx, c, "u")
	require.ErrorIs(t, err, mcache.ErrMiss)

	want := user{ID: 1, Name: "Alice"}
	require.NoError(t, mcache.SetJSON(ctx, c, "u", want, 0))
	raw, err := c.Get(ctx, "u")
	require.NoError(t, err)
	assert.JSONEq(t, `{"id":1,"name":"Alice"}`, string(raw))
	got, err := mcache.GetJSON[user](ctx, c, "u")
	require.NoError(t, err)
	assert.Equal(t, want, got)

	require.NoError(t, c.Set(ctx, "bad", []byte("not json"), 0))
	got, err = mcache.GetJSON[user](ctx, c, "bad")
	assert.ErrorContains(t, err, `mcache: decode "bad": `)
	assert.Zero(t, got)

	assert.ErrorContains(t, mcache.SetJSON(ctx, c, "nan", math.NaN(), 0), `mcache: encode "nan": `)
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
		{name: "does not call fn when reading the cache fails", scope: mcache.ScopeTenant, wantErr: mcache.ErrNoTenant, wantCalls: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			c := newBin(t, tt.scope)
			if tt.seed != nil {
				require.NoError(t, c.Set(ctx, "u", tt.seed, 0))
			}
			calls := 0
			got, err := mcache.Remember(ctx, c, "u", time.Minute, func(context.Context) (user, error) {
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

			if tt.scope == mcache.ScopeTenant {
				return
			}
			v, err := mcache.GetJSON[user](ctx, c, "u")
			if tt.wantCached == nil {
				assert.ErrorIs(t, err, mcache.ErrMiss)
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
	got, err := mcache.Remember(ctx, newBin(t, ""), "nan", 0, func(context.Context) (float64, error) {
		return math.NaN(), nil
	})
	require.ErrorContains(t, err, `mcache: encode "nan": `)
	assert.Zero(t, got)

	m := newManager(t, mcache.Config{Bins: map[string]mcache.BinConfig{
		"b": {Driver: spyDriver, Options: map[string]any{"fail_set": true}},
	}})
	u, err := mcache.Remember(ctx, m.MustBin("b"), "u", 0, func(context.Context) (user, error) {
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

		got, err := mcache.GetMultiJSON[user](ctx, c, "u1", "u2")
		require.NoError(t, err)
		assert.Empty(t, got)

		u1, u2, u3 := user{ID: 1, Name: "a"}, user{ID: 2, Name: "b"}, user{ID: 3, Name: "c"}
		require.NoError(t, mcache.SetMultiJSON(ctx, c, map[string]mcache.JSONItem[user]{
			"u1": {Value: u1},
			"u2": {Value: u2, TTL: time.Minute},
		}))
		require.NoError(t, mcache.SetMultiTTLJSON(ctx, c, map[string]user{"u3": u3}, 2*time.Minute))
		require.NoError(t, c.Set(ctx, "bad", []byte(`{"id":"x"}`), 0))
		raw, err := c.Get(ctx, "u1")
		require.NoError(t, err)
		assert.JSONEq(t, `{"id":1,"name":"a"}`, string(raw))

		all := []string{"u1", "u2", "u3", "bad", "missing"}
		got, err = mcache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1, "u2": u2, "u3": u3}, got, "undecodable values count as misses")

		time.Sleep(time.Minute)
		got, err = mcache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1, "u3": u3}, got, "u2 expires by its own TTL")
		time.Sleep(time.Minute)
		got, err = mcache.GetMultiJSON[user](ctx, c, all...)
		require.NoError(t, err)
		assert.Equal(t, map[string]user{"u1": u1}, got, "u3 expires by the batch ttl")

		err = mcache.SetMultiTTLJSON(ctx, c, map[string]float64{"ok": 1, "nan": math.NaN()}, 0)
		require.ErrorContains(t, err, `mcache: encode "nan": `)
		err = mcache.SetMultiJSON(ctx, c, map[string]mcache.JSONItem[float64]{"ok": {Value: 1}, "nan": {Value: math.NaN()}})
		require.ErrorContains(t, err, `mcache: encode "nan": `)
		_, err = c.Get(ctx, "ok")
		assert.ErrorIs(t, err, mcache.ErrMiss, "nothing is written when encoding fails")

		_, err = mcache.GetMultiJSON[user](ctx, newBin(t, mcache.ScopeTenant), "u1")
		assert.ErrorIs(t, err, mcache.ErrNoTenant)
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
			got, err := mcache.Remember(ctx, c, "n", time.Minute, fn)
			require.NoError(t, err)
			assert.Equal(t, step.want, got)
		}
	})
}

// oneWay 能编码成 JSON，但解码总是失败，模拟 fn 的结果编码后读不回来。
type oneWay struct{}

func (oneWay) MarshalJSON() ([]byte, error) { return []byte(`"one-way"`), nil }

func (*oneWay) UnmarshalJSON([]byte) error { return errors.New("cannot decode") }

// TestRememberDecodeError 验证 fn 的结果编码后解码不了时返回零值和带 key 的错误。
func TestRememberDecodeError(t *testing.T) {
	calls := 0
	got, err := mcache.Remember(context.Background(), newBin(t, ""), "k", 0, func(context.Context) (oneWay, error) {
		calls++
		return oneWay{}, nil
	})
	require.ErrorContains(t, err, `mcache: decode "k": `)
	assert.ErrorContains(t, err, "cannot decode")
	assert.Zero(t, got)
	assert.Equal(t, 1, calls)
}
