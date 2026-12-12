package memory_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mcache/memory"
)

// keys 返回 s 里 candidates 中还存在的 key，按 candidates 的顺序。会刷新这些 key 的最近使用时间。
func keys(t *testing.T, s mcache.Store, candidates ...string) []string {
	t.Helper()
	var got []string
	for _, k := range candidates {
		_, err := s.Get(context.Background(), k)
		if err == nil {
			got = append(got, k)
			continue
		}
		require.ErrorIs(t, err, mcache.ErrMiss)
	}
	return got
}

func TestStoreGetSet(t *testing.T) {
	ctx := context.Background()
	s := memory.New(0)

	_, err := s.Get(ctx, "k")
	require.ErrorIs(t, err, mcache.ErrMiss)

	in := []byte("v1")
	require.NoError(t, s.Set(ctx, "k", in, 0))
	in[0] = 'x' // 修改传入的切片不影响缓存
	got, err := s.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, "v1", string(got))
	got[0] = 'y' // 修改读出的切片不影响缓存
	got, err = s.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, "v1", string(got))

	require.NoError(t, s.Set(ctx, "k", []byte("v2"), 0))
	got, err = s.Get(ctx, "k")
	require.NoError(t, err)
	assert.Equal(t, "v2", string(got), "overwrites an existing key")
	assert.Equal(t, 1, s.Len())
}

// TestStoreExpire 用 synctest 的假时钟验证过期，以及读到过期条目时删除它。
func TestStoreExpire(t *testing.T) {
	tests := []struct {
		name string
		ttl  time.Duration
		want time.Duration // 实际的过期时间，0 表示不过期
	}{
		{name: "positive ttl", ttl: 10 * time.Second, want: 10 * time.Second},
		{name: "ttl 0 never expires", ttl: 0},
		{name: "negative ttl never expires", ttl: -time.Second},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx := context.Background()
				s := memory.New(0)
				require.NoError(t, s.Set(ctx, "k", []byte("v"), tt.ttl))
				if tt.want == 0 {
					time.Sleep(100 * 365 * 24 * time.Hour)
					assert.Equal(t, []string{"k"}, keys(t, s, "k"))
					return
				}
				time.Sleep(tt.want - time.Nanosecond)
				assert.Equal(t, []string{"k"}, keys(t, s, "k"), "not expired yet")
				time.Sleep(time.Nanosecond)
				assert.Equal(t, 1, s.Len(), "an expired entry stays until it is read")
				assert.Empty(t, keys(t, s, "k"), "should have expired")
				assert.Zero(t, s.Len(), "an expired entry should be deleted when read")
			})
		})
	}
}

// TestStoreOverwriteTTL 验证覆盖已有 key 时过期时间也一起更新。
func TestStoreOverwriteTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s := memory.New(0)
		require.NoError(t, s.Set(ctx, "k", []byte("v"), time.Second))
		require.NoError(t, s.Set(ctx, "k", []byte("v"), 0))
		time.Sleep(time.Hour)
		assert.Equal(t, []string{"k"}, keys(t, s, "k"))
	})
}

func TestStoreLRU(t *testing.T) {
	type op struct {
		set bool // true 是 Set，false 是 Get
		key string
	}
	set := func(k string) op { return op{set: true, key: k} }
	get := func(k string) op { return op{key: k} }
	tests := []struct {
		name string
		max  int
		ops  []op
		want []string // 最后还在的 key（在 a、b、c、d 里按字母顺序）
	}{
		{name: "unlimited", max: 0, ops: []op{set("a"), set("b"), set("c"), set("d")}, want: []string{"a", "b", "c", "d"}},
		{name: "evicts the earliest written", max: 2, ops: []op{set("a"), set("b"), set("c")}, want: []string{"b", "c"}},
		{name: "Get refreshes recency", max: 2, ops: []op{set("a"), set("b"), get("a"), set("c")}, want: []string{"a", "c"}},
		{name: "Set on an existing key refreshes recency", max: 2, ops: []op{set("a"), set("b"), set("a"), set("c")}, want: []string{"a", "c"}},
		{name: "Get on a missing key has no effect", max: 2, ops: []op{set("a"), set("b"), get("x"), set("c")}, want: []string{"b", "c"}},
		{name: "consecutive evictions", max: 2, ops: []op{set("a"), set("b"), set("c"), set("d")}, want: []string{"c", "d"}},
		{name: "keeps only one entry", max: 1, ops: []op{set("a"), set("b")}, want: []string{"b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := memory.New(tt.max)
			for _, o := range tt.ops {
				if o.set {
					require.NoError(t, s.Set(ctx, o.key, []byte(o.key), 0))
				} else {
					_, _ = s.Get(ctx, o.key)
				}
			}
			assert.Equal(t, len(tt.want), s.Len())
			assert.Equal(t, tt.want, keys(t, s, "a", "b", "c", "d"))
		})
	}
}

func TestStoreDelete(t *testing.T) {
	ctx := context.Background()
	all := []string{"p:a:1", "p:a:2", "p:ab:1", "p:b:1", "q:a:1"}
	tests := []struct {
		name string
		del  func(s *memory.Store) error
		want []string
	}{
		{name: "Delete", del: func(s *memory.Store) error { return s.Delete(ctx, "p:a:1", "p:b:1", "missing") }, want: []string{"p:a:2", "p:ab:1", "q:a:1"}},
		{name: "Delete without keys", del: func(s *memory.Store) error { return s.Delete(ctx) }, want: all},
		{name: "DeletePrefix", del: func(s *memory.Store) error { return s.DeletePrefix(ctx, "p:a:") }, want: []string{"p:ab:1", "p:b:1", "q:a:1"}},
		{name: "DeletePrefix with no match", del: func(s *memory.Store) error { return s.DeletePrefix(ctx, "x:") }, want: all},
		{name: "DeletePrefix with an empty prefix deletes everything", del: func(s *memory.Store) error { return s.DeletePrefix(ctx, "") }, want: nil},
		{name: "Close clears everything", del: func(s *memory.Store) error { return s.Close() }, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := memory.New(0)
			for _, k := range all {
				require.NoError(t, s.Set(ctx, k, []byte(k), 0))
			}
			require.NoError(t, tt.del(s))
			assert.Equal(t, tt.want, keys(t, s, all...))
			assert.Equal(t, len(tt.want), s.Len())
		})
	}
}

// TestStoreConcurrent 在 -race 下检查并发读写没有数据竞争。
func TestStoreConcurrent(t *testing.T) {
	ctx := context.Background()
	s := memory.New(50)
	var wg sync.WaitGroup
	for g := range 8 {
		wg.Go(func() {
			for i := range 200 {
				k := fmt.Sprintf("k%d", (g*200+i)%100)
				_ = s.Set(ctx, k, []byte(k), time.Minute)
				_, _ = s.Get(ctx, k)
				_ = s.SetMulti(ctx, map[string]mcache.Item{k: {Value: []byte(k)}, k + "m": {Value: []byte(k), TTL: time.Minute}})
				_, _ = s.GetMulti(ctx, k, k+"m", "missing")
				if i%50 == 0 {
					_ = s.Delete(ctx, k)
					_ = s.DeletePrefix(ctx, "k1")
				}
			}
		})
	}
	wg.Wait()
	assert.LessOrEqual(t, s.Len(), 50)
}

func TestStoreMulti(t *testing.T) {
	ctx := context.Background()
	s := memory.New(0)

	got, err := s.GetMulti(ctx, "a", "b")
	require.NoError(t, err)
	assert.Empty(t, got, "no error when nothing is found")

	in := map[string]mcache.Item{"a": {Value: []byte("1")}, "b": {Value: []byte("2")}}
	require.NoError(t, s.SetMulti(ctx, in))
	in["a"].Value[0] = 'x' // 修改传入的切片不影响缓存
	require.NoError(t, s.SetMulti(ctx, nil), "does nothing when there are no items")

	got, err = s.GetMulti(ctx, "a", "missing", "b", "a")
	require.NoError(t, err)
	assert.Equal(t, map[string][]byte{"a": []byte("1"), "b": []byte("2")}, got, "missing keys are left out and duplicate keys are merged")
	got["a"][0] = 'y' // 修改读出的切片不影响缓存
	got, err = s.GetMulti(ctx, "a")
	require.NoError(t, err)
	assert.Equal(t, "1", string(got["a"]))

	got, err = s.GetMulti(ctx)
	require.NoError(t, err)
	assert.Empty(t, got)
}

// TestStoreMultiExpire 用 synctest 的假时钟验证 SetMulti 每项单独的过期时间，以及 GetMulti 删除过期条目。
func TestStoreMultiExpire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx := context.Background()
		s := memory.New(0)
		require.NoError(t, s.SetMulti(ctx, map[string]mcache.Item{
			"short":    {Value: []byte("v"), TTL: 10 * time.Second},
			"long":     {Value: []byte("v"), TTL: time.Minute},
			"zero":     {Value: []byte("v"), TTL: 0},
			"negative": {Value: []byte("v"), TTL: -time.Second},
		}))
		all := []string{"long", "negative", "short", "zero"}

		time.Sleep(10*time.Second - time.Nanosecond)
		got, err := s.GetMulti(ctx, all...)
		require.NoError(t, err)
		assert.Len(t, got, 4, "not expired yet")

		time.Sleep(time.Nanosecond)
		got, err = s.GetMulti(ctx, all...)
		require.NoError(t, err)
		assert.NotContains(t, got, "short")
		assert.Len(t, got, 3)
		assert.Equal(t, 3, s.Len(), "GetMulti should delete expired entries it reads")

		time.Sleep(100 * 365 * 24 * time.Hour)
		assert.Equal(t, []string{"negative", "zero"}, keys(t, s, all...), "a TTL less than or equal to 0 never expires")
	})
}

// TestStoreMultiLRU 验证批量读写也参与 LRU：GetMulti 刷新最近使用，SetMulti 超过上限时淘汰。
func TestStoreMultiLRU(t *testing.T) {
	ctx := context.Background()
	s := memory.New(2)
	require.NoError(t, s.Set(ctx, "a", []byte("a"), 0))
	require.NoError(t, s.Set(ctx, "b", []byte("b"), 0))
	_, err := s.GetMulti(ctx, "a")
	require.NoError(t, err)
	require.NoError(t, s.SetMulti(ctx, map[string]mcache.Item{"c": {Value: []byte("c")}}))
	assert.Equal(t, []string{"a", "c"}, keys(t, s, "a", "b", "c"), "a, read by GetMulti, should stay")

	require.NoError(t, s.SetMulti(ctx, map[string]mcache.Item{"d": {}, "e": {}, "f": {}}))
	assert.Equal(t, 2, s.Len(), "when a batch exceeds the limit only that many entries remain")
}

// TestDriver 验证通过 mcache.New 使用 memory 驱动：参数解码和校验。
func TestDriver(t *testing.T) {
	tests := []struct {
		name    string
		options map[string]any
		wantMax int // 期望的 max_entries，-1 表示期望创建失败
		wantErr string
	}{
		{name: "no options", wantMax: 0},
		{name: "max_entries", options: map[string]any{"max_entries": 2}, wantMax: 2},
		{name: "max_entries as a string", options: map[string]any{"max_entries": "2"}, wantMax: 2},
		{name: "negative max_entries", options: map[string]any{"max_entries": -1}, wantMax: -1, wantErr: "mcache: open bin local: max_entries must not be negative"},
		{name: "unknown option", options: map[string]any{"size": 2}, wantMax: -1, wantErr: "mcache: open bin local: decode options: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := mcache.New(mcache.Config{Bins: map[string]mcache.BinConfig{
				"local": {Driver: memory.Name, Options: tt.options},
			}}, mcache.Env{})
			if tt.wantMax < 0 {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			t.Cleanup(func() { _ = m.Close() })

			ctx := context.Background()
			c := m.MustBin("local")
			for _, k := range []string{"a", "b", "c"} {
				require.NoError(t, c.Set(ctx, k, []byte(k), 0))
			}
			hits := 0
			for _, k := range []string{"a", "b", "c"} {
				if _, err := c.Get(ctx, k); err == nil {
					hits++
				}
			}
			want := 3
			if tt.wantMax > 0 {
				want = tt.wantMax
			}
			assert.Equal(t, want, hits)
		})
	}
}
