package redis

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mcache"
)

// errBoom 是 fakeRedis 按 fail 配置注入的错误。
var errBoom = errors.New("boom")

// fakeRedis 是测试用的内存 Redis：作为 hook 加到客户端上，在内存里执行命令后直接返回，不调用 next，
// 所以单元测试不会连接 Redis。只支持驱动用到的 GET、SET、UNLINK、SCAN。
type fakeRedis struct {
	mu       sync.Mutex
	data     map[string]string // key → 值
	fail     map[string]error  // "命令 第一个参数"（如 "get k"、"scan 0"）→ 执行这条命令时返回的错误
	pageSize int               // SCAN 每页返回的 key 数，小于等于 0 表示一页返回全部
	scanSnap []string          // 游标为 0 的 SCAN 开始时所有 key 的快照（排好序），后面的页从这里取
	rounds   [][]string        // 每次往返（一条命令或一个 pipeline）发送的命令，按发送顺序
	dials    int               // 尝试连接 Redis 的次数，应当始终为 0
}

var _ goredis.Hook = (*fakeRedis)(nil)

// newFakeRedis 创建 fakeRedis，data 是 Redis 里原有的数据。
func newFakeRedis(data map[string]string) *fakeRedis {
	f := &fakeRedis{data: maps.Clone(data)}
	if f.data == nil {
		f.data = map[string]string{}
	}
	return f
}

func (f *fakeRedis) DialHook(goredis.DialHook) goredis.DialHook {
	return func(context.Context, string, string) (net.Conn, error) {
		f.mu.Lock()
		f.dials++
		f.mu.Unlock()
		return nil, errors.New("fake redis: unexpected dial")
	}
}

func (f *fakeRedis) ProcessHook(goredis.ProcessHook) goredis.ProcessHook {
	return func(_ context.Context, cmd goredis.Cmder) error {
		return f.exec(cmd)
	}
}

func (f *fakeRedis) ProcessPipelineHook(goredis.ProcessPipelineHook) goredis.ProcessPipelineHook {
	return func(_ context.Context, cmds []goredis.Cmder) error {
		return f.exec(cmds...)
	}
}

// exec 在一次往返里依次执行 cmds 并记录下来。和 go-redis 一样返回第一个出错命令的错误，
// key 不存在（goredis.Nil）也算。
func (f *fakeRedis) exec(cmds ...goredis.Cmder) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	round := make([]string, len(cmds))
	var first error
	for i, cmd := range cmds {
		round[i] = renderArgs(cmd.Args())
		f.run(cmd)
		if err := cmd.Err(); err != nil && first == nil {
			first = err
		}
	}
	f.rounds = append(f.rounds, round)
	return first
}

// run 执行一条命令，把结果或错误写到 cmd 里。
func (f *fakeRedis) run(cmd goredis.Cmder) {
	args := cmd.Args()
	if err, ok := f.fail[fmt.Sprintf("%v %v", args[0], args[1])]; ok {
		cmd.SetErr(err)
		return
	}
	switch args[0] {
	case "get":
		v, ok := f.data[args[1].(string)]
		if !ok {
			cmd.SetErr(goredis.Nil)
			return
		}
		cmd.(*goredis.StringCmd).SetVal(v)
	case "set":
		f.data[args[1].(string)] = string(args[2].([]byte))
		cmd.(*goredis.StatusCmd).SetVal("OK")
	case "unlink":
		var n int64
		for _, k := range args[1:] {
			if _, ok := f.data[k.(string)]; ok {
				delete(f.data, k.(string))
				n++
			}
		}
		cmd.(*goredis.IntCmd).SetVal(n)
	case "scan":
		f.scan(cmd.(*goredis.ScanCmd), args)
	default:
		cmd.SetErr(fmt.Errorf("fake redis: unsupported command %v", args[0]))
	}
}

// scan 实现 SCAN cursor MATCH pattern COUNT n：游标为 0 时给所有 key 拍快照，按 pageSize 分页，
// 游标是下一页的序号，最后一页返回 0。快照之后删除的 key 不影响分页，和 Redis 一样，
// 整个遍历期间一直存在的 key 一定会返回。MATCH 只支持 DeletePrefix 生成的“转义后的前缀 + *”。
func (f *fakeRedis) scan(cmd *goredis.ScanCmd, args []any) {
	cursor := args[1].(uint64)
	prefix, ok := literalPrefix(args[3].(string))
	if !ok {
		cmd.SetErr(fmt.Errorf("fake redis: unsupported match pattern %q", args[3]))
		return
	}
	if cursor == 0 {
		f.scanSnap = slices.Sorted(maps.Keys(f.data))
	}
	size := f.pageSize
	if size <= 0 {
		size = max(len(f.scanSnap), 1)
	}
	start := min(int(cursor)*size, len(f.scanSnap))
	end := min(start+size, len(f.scanSnap))
	var page []string
	for _, k := range f.scanSnap[start:end] {
		if strings.HasPrefix(k, prefix) {
			page = append(page, k)
		}
	}
	next := cursor + 1
	if end == len(f.scanSnap) {
		next = 0
	}
	cmd.SetVal(page, next)
}

// Rounds 返回到目前为止每次往返发送的命令。
func (f *fakeRedis) Rounds() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.rounds)
}

// Data 返回 Redis 里现在的数据。
func (f *fakeRedis) Data() map[string]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return maps.Clone(f.data)
}

// Dials 返回尝试连接 Redis 的次数。
func (f *fakeRedis) Dials() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.dials
}

// literalPrefix 把“转义后的前缀 + *”形式的匹配模式还原成前缀；含有未转义的通配符时返回 false。
func literalPrefix(pattern string) (string, bool) {
	body, ok := strings.CutSuffix(pattern, "*")
	if !ok {
		return "", false
	}
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		switch c := body[i]; c {
		case '\\':
			i++
			if i == len(body) {
				return "", false
			}
			b.WriteByte(body[i])
		case '*', '?', '[', ']':
			return "", false
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), true
}

// renderArgs 把命令参数拼成一行，如 "set k v ex 60"，[]byte 按字符串显示。
func renderArgs(args []any) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if b, ok := a.([]byte); ok {
			parts[i] = string(b)
			continue
		}
		parts[i] = fmt.Sprint(a)
	}
	return strings.Join(parts, " ")
}

// newFakeStore 创建 Store，客户端连着 f，命令都由 f 在内存里执行。测试结束时检查没有连接过 Redis。
func newFakeStore(t *testing.T, f *fakeRedis) *Store {
	t.Helper()
	client := goredis.NewClient(&goredis.Options{Addr: "127.0.0.1:1"})
	client.AddHook(f)
	t.Cleanup(func() {
		_ = client.Close()
		assert.Zero(t, f.Dials(), "the client should never dial Redis")
	})
	return New(client)
}

func TestFakeRedisLiteralPrefix(t *testing.T) {
	tests := []struct {
		pattern string
		want    string
		wantOK  bool
	}{
		{pattern: "p:*", want: "p:", wantOK: true},
		{pattern: `p\[1\]\*\?\\:*`, want: `p[1]*?\:`, wantOK: true},
		{pattern: "p:", wantOK: false},
		{pattern: "p*:*", wantOK: false},
		{pattern: "p[1]:*", wantOK: false},
		{pattern: `p\*`, wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.pattern, func(t *testing.T) {
			got, ok := literalPrefix(tt.pattern)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStoreGet(t *testing.T) {
	tests := []struct {
		name    string
		data    map[string]string
		fail    map[string]error
		want    []byte
		wantIs  error
		wantErr string // 为空表示期望成功
	}{
		{name: "hit", data: map[string]string{"k": "v"}, want: []byte("v")},
		{name: "miss", data: map[string]string{"other": "v"}, wantIs: mcache.ErrMiss, wantErr: "mcache: miss"},
		{name: "error", data: map[string]string{"k": "v"}, fail: map[string]error{"get k": errBoom}, wantIs: errBoom, wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRedis(tt.data)
			f.fail = tt.fail
			got, err := newFakeStore(t, f).Get(t.Context(), "k")
			assert.Equal(t, [][]string{{"get k"}}, f.Rounds())
			if tt.wantErr != "" {
				require.ErrorIs(t, err, tt.wantIs)
				assert.EqualError(t, err, tt.wantErr)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStoreGetMulti(t *testing.T) {
	data := map[string]string{"a": "1", "c": "3"}
	tests := []struct {
		name   string
		keys   []string
		fail   map[string]error
		want   map[string][]byte
		wantIs error // 为 nil 表示期望成功
	}{
		{
			name: "returns hits only",
			keys: []string{"a", "b", "c"},
			want: map[string][]byte{"a": []byte("1"), "c": []byte("3")},
		},
		{name: "all miss", keys: []string{"x", "y"}, want: map[string][]byte{}},
		{
			// 第一个出错的命令不是 Nil，Pipelined 直接返回这个错误
			name:   "first failed command is an error",
			keys:   []string{"a", "c"},
			fail:   map[string]error{"get a": errBoom},
			wantIs: errBoom,
		},
		{
			// Pipelined 返回的是第一个出错命令 b 的 Nil，要逐个检查才能发现 c 的错误
			name:   "error after a miss",
			keys:   []string{"a", "b", "c"},
			fail:   map[string]error{"get c": errBoom},
			wantIs: errBoom,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRedis(data)
			f.fail = tt.fail
			got, err := newFakeStore(t, f).GetMulti(t.Context(), tt.keys...)

			want := make([]string, len(tt.keys))
			for i, k := range tt.keys {
				want[i] = "get " + k
			}
			assert.Equal(t, [][]string{want}, f.Rounds(), "all keys are read in one pipeline")
			if tt.wantIs != nil {
				require.ErrorIs(t, err, tt.wantIs)
				assert.Nil(t, got)
				return
			}
			require.NoError(t, err)
			assert.NotNil(t, got)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestStoreSet(t *testing.T) {
	tests := []struct {
		name string
		ttl  time.Duration
		want string // 发送的命令
	}{
		{name: "zero TTL does not expire", ttl: 0, want: "set k v"},
		{name: "KEEPTTL value does not keep the old TTL", ttl: goredis.KeepTTL, want: "set k v"},
		{name: "negative TTL does not expire", ttl: -5 * time.Second, want: "set k v"},
		{name: "TTL in seconds", ttl: time.Minute, want: "set k v ex 60"},
		{name: "TTL in milliseconds", ttl: 1500 * time.Millisecond, want: "set k v px 1500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRedis(map[string]string{"k": "old"})
			require.NoError(t, newFakeStore(t, f).Set(t.Context(), "k", []byte("v"), tt.ttl))
			assert.Equal(t, [][]string{{tt.want}}, f.Rounds())
			assert.Equal(t, map[string]string{"k": "v"}, f.Data())
		})
	}

	t.Run("error", func(t *testing.T) {
		f := newFakeRedis(nil)
		f.fail = map[string]error{"set k": errBoom}
		err := newFakeStore(t, f).Set(t.Context(), "k", []byte("v"), time.Minute)
		require.ErrorIs(t, err, errBoom)
		assert.Empty(t, f.Data())
	})
}

func TestStoreSetMulti(t *testing.T) {
	items := map[string]mcache.Item{
		"a": {Value: []byte("1")},
		"b": {Value: []byte("2"), TTL: goredis.KeepTTL},
		"c": {Value: []byte("3"), TTL: 30 * time.Second},
		"d": {Value: []byte("4"), TTL: 250 * time.Millisecond},
	}
	wantCmds := []string{"set a 1", "set b 2", "set c 3 ex 30", "set d 4 px 250"}

	t.Run("success", func(t *testing.T) {
		f := newFakeRedis(map[string]string{"a": "old", "z": "26"})
		require.NoError(t, newFakeStore(t, f).SetMulti(t.Context(), items))
		rounds := f.Rounds()
		require.Len(t, rounds, 1, "all items are written in one pipeline")
		assert.ElementsMatch(t, wantCmds, rounds[0], "TTL <= 0 is sent without an expiration")
		assert.Equal(t, map[string]string{"a": "1", "b": "2", "c": "3", "d": "4", "z": "26"}, f.Data())
	})

	t.Run("error", func(t *testing.T) {
		f := newFakeRedis(nil)
		f.fail = map[string]error{"set b": errBoom}
		err := newFakeStore(t, f).SetMulti(t.Context(), items)
		require.ErrorIs(t, err, errBoom)
		rounds := f.Rounds()
		require.Len(t, rounds, 1)
		assert.ElementsMatch(t, wantCmds, rounds[0], "the whole pipeline is still sent")
	})
}

func TestStoreDelete(t *testing.T) {
	t.Run("success", func(t *testing.T) {
		f := newFakeRedis(map[string]string{"a": "1", "b": "2", "c": "3"})
		require.NoError(t, newFakeStore(t, f).Delete(t.Context(), "a", "missing", "c"))
		assert.Equal(t, [][]string{{"unlink a", "unlink missing", "unlink c"}}, f.Rounds(),
			"one UNLINK per key in one pipeline")
		assert.Equal(t, map[string]string{"b": "2"}, f.Data())
	})

	t.Run("error", func(t *testing.T) {
		f := newFakeRedis(map[string]string{"a": "1", "b": "2"})
		f.fail = map[string]error{"unlink a": errBoom}
		err := newFakeStore(t, f).Delete(t.Context(), "a", "b")
		require.ErrorIs(t, err, errBoom)
		assert.Equal(t, map[string]string{"a": "1"}, f.Data(), "the other keys in the pipeline are still deleted")
	})
}

func TestStoreDeletePrefix(t *testing.T) {
	// 排好序后是 other:1 p:a | p:b p:c | q:1，每页 2 个时分 3 页，第 3 页没有匹配的 key
	data := map[string]string{"other:1": "1", "p:a": "2", "p:b": "3", "p:c": "4", "q:1": "5"}
	const (
		scan0 = "scan 0 match p:* count 1000"
		scan1 = "scan 1 match p:* count 1000"
		scan2 = "scan 2 match p:* count 1000"
	)
	tests := []struct {
		name       string
		data       map[string]string
		prefix     string
		pageSize   int
		fail       map[string]error
		wantIs     error // 为 nil 表示期望成功
		wantRounds [][]string
		wantData   map[string]string
	}{
		{
			name:       "single page",
			data:       data,
			prefix:     "p:",
			wantRounds: [][]string{{scan0}, {"unlink p:a", "unlink p:b", "unlink p:c"}},
			wantData:   map[string]string{"other:1": "1", "q:1": "5"},
		},
		{
			name:     "scans until the cursor returns to 0 and skips empty pages",
			data:     data,
			prefix:   "p:",
			pageSize: 2,
			wantRounds: [][]string{
				{scan0}, {"unlink p:a"},
				{scan1}, {"unlink p:b", "unlink p:c"},
				{scan2},
			},
			wantData: map[string]string{"other:1": "1", "q:1": "5"},
		},
		{
			name:       "nothing to delete",
			data:       map[string]string{"q:1": "5"},
			prefix:     "p:",
			wantRounds: [][]string{{scan0}},
			wantData:   map[string]string{"q:1": "5"},
		},
		{
			name:       "glob characters in the prefix are escaped",
			data:       map[string]string{"a[1]*?\\:x": "1", "a1:x": "2"},
			prefix:     "a[1]*?\\:",
			wantRounds: [][]string{{`scan 0 match a\[1\]\*\?\\:* count 1000`}, {"unlink a[1]*?\\:x"}},
			wantData:   map[string]string{"a1:x": "2"},
		},
		{
			name:       "SCAN fails",
			data:       data,
			prefix:     "p:",
			fail:       map[string]error{"scan 0": errBoom},
			wantIs:     errBoom,
			wantRounds: [][]string{{scan0}},
			wantData:   data,
		},
		{
			name:       "SCAN fails on a later page",
			data:       data,
			prefix:     "p:",
			pageSize:   2,
			fail:       map[string]error{"scan 1": errBoom},
			wantIs:     errBoom,
			wantRounds: [][]string{{scan0}, {"unlink p:a"}, {scan1}},
			wantData:   map[string]string{"other:1": "1", "p:b": "3", "p:c": "4", "q:1": "5"},
		},
		{
			name:       "UNLINK fails",
			data:       data,
			prefix:     "p:",
			pageSize:   2,
			fail:       map[string]error{"unlink p:b": errBoom},
			wantIs:     errBoom,
			wantRounds: [][]string{{scan0}, {"unlink p:a"}, {scan1}, {"unlink p:b", "unlink p:c"}},
			wantData:   map[string]string{"other:1": "1", "p:b": "3", "q:1": "5"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeRedis(tt.data)
			f.pageSize = tt.pageSize
			f.fail = tt.fail
			err := newFakeStore(t, f).DeletePrefix(t.Context(), tt.prefix)
			if tt.wantIs != nil {
				assert.ErrorIs(t, err, tt.wantIs)
			} else {
				assert.NoError(t, err)
			}
			assert.Equal(t, tt.wantRounds, f.Rounds())
			assert.Equal(t, tt.wantData, f.Data())
		})
	}
}

// newFakeCluster 按 slots 创建 ClusterClient，不连接 Redis：集群拓扑由 ClusterSlots 给出，
// 每个节点（主节点和从节点）的客户端连着 nodes 里同地址的 fakeRedis。
func newFakeCluster(t *testing.T, slots []goredis.ClusterSlot, nodes map[string]*fakeRedis) *goredis.ClusterClient {
	t.Helper()
	cc := goredis.NewClusterClient(&goredis.ClusterOptions{
		ClusterSlots: func(context.Context) ([]goredis.ClusterSlot, error) { return slots, nil },
	})
	cc.OnNewNode(func(c *goredis.Client) {
		f, ok := nodes[c.Options().Addr]
		if !ok {
			t.Errorf("unexpected cluster node %s", c.Options().Addr)
			f = newFakeRedis(nil)
		}
		c.AddHook(f)
	})
	t.Cleanup(func() {
		_ = cc.Close()
		for addr, f := range nodes {
			assert.Zero(t, f.Dials(), "node %s should never dial Redis", addr)
		}
	})
	return cc
}

// TestStoreDeletePrefixCluster 验证集群模式下对每个主节点分别 SCAN + UNLINK，不在从节点上执行。
func TestStoreDeletePrefixCluster(t *testing.T) {
	slots := []goredis.ClusterSlot{
		{Start: 0, End: 8191, Nodes: []goredis.ClusterNode{{Addr: "127.0.0.1:7001"}}},
		{Start: 8192, End: 16383, Nodes: []goredis.ClusterNode{{Addr: "127.0.0.1:7002"}, {Addr: "127.0.0.1:7003"}}},
	}
	const scan0 = "scan 0 match p:* count 1000"

	t.Run("success", func(t *testing.T) {
		m1 := newFakeRedis(map[string]string{"p:a": "1", "q:1": "2"})
		m2 := newFakeRedis(map[string]string{"p:b": "3", "p:c": "4"})
		replica := newFakeRedis(map[string]string{"p:b": "3", "p:c": "4"})
		cc := newFakeCluster(t, slots, map[string]*fakeRedis{
			"127.0.0.1:7001": m1, "127.0.0.1:7002": m2, "127.0.0.1:7003": replica,
		})

		require.NoError(t, New(cc).DeletePrefix(t.Context(), "p:"))
		assert.Equal(t, [][]string{{scan0}, {"unlink p:a"}}, m1.Rounds())
		assert.Equal(t, map[string]string{"q:1": "2"}, m1.Data())
		assert.Equal(t, [][]string{{scan0}, {"unlink p:b", "unlink p:c"}}, m2.Rounds())
		assert.Empty(t, m2.Data())
		assert.Empty(t, replica.Rounds(), "replicas receive no commands")
	})

	t.Run("error on one master", func(t *testing.T) {
		m1 := newFakeRedis(map[string]string{"p:a": "1"})
		m2 := newFakeRedis(map[string]string{"p:b": "2"})
		m2.fail = map[string]error{"scan 0": errBoom}
		cc := newFakeCluster(t, slots, map[string]*fakeRedis{
			"127.0.0.1:7001": m1, "127.0.0.1:7002": m2, "127.0.0.1:7003": newFakeRedis(nil),
		})

		require.ErrorIs(t, New(cc).DeletePrefix(t.Context(), "p:"), errBoom)
		assert.Empty(t, m1.Data(), "the other masters are still cleaned")
		assert.Equal(t, map[string]string{"p:b": "2"}, m2.Data())
	})
}
