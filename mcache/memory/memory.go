// Package memory 是 mcache 包的进程内驱动，在 init() 里以 memory 为名注册。
//
// 应用空导入本包后，bin 配置里就可以写 driver: memory：
//
//	import _ "github.com/qq1060656096/drugox/mcache/memory"
//
//	cache:
//	  bins:
//	    local:
//	      driver: memory
//	      max_entries: 10000   # 最多保存的条目数，超过时淘汰最久没用的；0 或不写表示不限
//
// 数据只在当前进程里，多个实例之间不共享，适合单机部署、进程内热点数据和测试。
// 多实例部署时 Delete、DeleteAll 也只删除当前进程里的数据，其他实例里同一个 key 的旧值还在，
// 直到过期或被淘汰；修改数据后要所有实例立即看到的，用 redis 驱动。
//
// 过期的条目不会被后台清理：读到时发现过期才删除，或者被 LRU 淘汰。
// 不设置 max_entries 时，写入后再也不读的条目会一直占着内存，生产环境建议设置 max_entries。
// 写入和读出时都会复制值，调用方之后修改自己的切片不会影响缓存里的数据。
// DeleteAll（DeletePrefix）需要遍历全部条目。
package memory

import (
	"bytes"
	"container/list"
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mcache"
)

// Name 是本驱动注册的名字。
const Name = "memory"

func init() {
	mcache.Register(Name, factory)
}

// options 是 memory 驱动的参数。
type options struct {
	// MaxEntries 是最多保存的条目数，0 表示不限。
	MaxEntries int `mapstructure:"max_entries"`
}

// factory 按 bin 的驱动参数创建 Store。
func factory(opts map[string]any, _ mcache.Env) (mcache.Store, error) {
	var o options
	if err := mcache.DecodeOptions(opts, &o); err != nil {
		return nil, err
	}
	if o.MaxEntries < 0 {
		return nil, errors.New("max_entries must not be negative")
	}
	return New(o.MaxEntries), nil
}

// Store 是进程内的缓存存储，实现 mcache.Store，可以并发使用。
type Store struct {
	mu         sync.Mutex
	maxEntries int
	ll         *list.List               // 按最近使用排序，最近用过的在最前面，元素值是 *entry
	items      map[string]*list.Element // key → ll 里的元素
}

// entry 是一个缓存条目。
type entry struct {
	key      string
	value    []byte
	expireAt time.Time // 零值表示不过期
}

// expired 判断条目在 now 时是否已经过期。
func (e *entry) expired(now time.Time) bool {
	return !e.expireAt.IsZero() && !now.Before(e.expireAt)
}

var _ mcache.Store = (*Store)(nil)

// New 创建 Store。maxEntries 大于 0 时最多保存这么多条，超过时淘汰最久没有读写的条目（LRU）；
// 小于等于 0 表示不限。
func New(maxEntries int) *Store {
	return &Store{
		maxEntries: maxEntries,
		ll:         list.New(),
		items:      make(map[string]*list.Element),
	}
}

// Get 返回 key 的值的副本，不存在或已过期时返回 mcache.ErrMiss，过期的条目同时删除。
func (s *Store) Get(_ context.Context, key string) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.get(key, time.Now())
	if !ok {
		return nil, mcache.ErrMiss
	}
	return v, nil
}

// GetMulti 返回 keys 里存在且没过期的值的副本，没命中的 key 不在结果里，过期的条目同时删除。
// 整批只加一次锁。
func (s *Store) GetMulti(_ context.Context, keys ...string) (map[string][]byte, error) {
	out := make(map[string][]byte, len(keys))
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		if v, ok := s.get(k, now); ok {
			out[k] = v
		}
	}
	return out, nil
}

// Set 保存 value 的副本，ttl 小于等于 0 表示不过期。超过 maxEntries 时淘汰最久没用的条目。
func (s *Store) Set(_ context.Context, key string, value []byte, ttl time.Duration) error {
	e := newEntry(key, value, ttl, time.Now())
	s.mu.Lock()
	defer s.mu.Unlock()
	s.put(e)
	return nil
}

// SetMulti 保存 items 里每个值的副本，每项的 TTL 小于等于 0 表示不过期。整批只加一次锁；
// 超过 maxEntries 时淘汰最久没用的条目，items 比 maxEntries 还多时同一批里先写入的也会被淘汰。
func (s *Store) SetMulti(_ context.Context, items map[string]mcache.Item) error {
	now := time.Now()
	es := make([]*entry, 0, len(items))
	for k, it := range items {
		es = append(es, newEntry(k, it.Value, it.TTL, now))
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, e := range es {
		s.put(e)
	}
	return nil
}

// Delete 删除 keys，不存在的 key 忽略。
func (s *Store) Delete(_ context.Context, keys ...string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, k := range keys {
		if el, ok := s.items[k]; ok {
			s.remove(el)
		}
	}
	return nil
}

// DeletePrefix 删除所有以 prefix 开头的 key，需要遍历全部条目。
func (s *Store) DeletePrefix(_ context.Context, prefix string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, el := range s.items {
		if strings.HasPrefix(k, prefix) {
			s.remove(el)
		}
	}
	return nil
}

// Len 返回当前保存的条目数，包括已经过期但还没有删除的条目。
func (s *Store) Len() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ll.Len()
}

// Close 清空所有条目，之后 Store 仍然可用。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.items)
	s.ll.Init()
	return nil
}

// newEntry 创建 key 的条目，保存 value 的副本；ttl 小于等于 0 表示不过期。
func newEntry(key string, value []byte, ttl time.Duration, now time.Time) *entry {
	e := &entry{key: key, value: bytes.Clone(value)}
	if ttl > 0 {
		e.expireAt = now.Add(ttl)
	}
	return e
}

// get 返回 key 在 now 时的值的副本，并把它标记为最近使用；不存在或已过期时返回 false，
// 过期的条目同时删除。调用方必须持有 s.mu。
func (s *Store) get(key string, now time.Time) ([]byte, bool) {
	el, ok := s.items[key]
	if !ok {
		return nil, false
	}
	e := el.Value.(*entry)
	if e.expired(now) {
		s.remove(el)
		return nil, false
	}
	s.ll.MoveToFront(el)
	return bytes.Clone(e.value), true
}

// put 写入条目：key 已存在时替换并标记为最近使用；超过 maxEntries 时淘汰最久没用的条目。
// 调用方必须持有 s.mu。
func (s *Store) put(e *entry) {
	if el, ok := s.items[e.key]; ok {
		el.Value = e
		s.ll.MoveToFront(el)
		return
	}
	s.items[e.key] = s.ll.PushFront(e)
	if s.maxEntries > 0 && s.ll.Len() > s.maxEntries {
		s.remove(s.ll.Back())
	}
}

// remove 删除一个条目，调用方必须持有 s.mu。
func (s *Store) remove(el *list.Element) {
	s.ll.Remove(el)
	delete(s.items, el.Value.(*entry).key)
}
