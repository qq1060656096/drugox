// Package null 是 mcache 包的空驱动，在 init() 里以 null 为名注册，对应 Drupal 的 NullBackend：
// 什么都不存，读永远没命中。
//
// 开发或排查问题时想关掉某个 bin，只改配置，不改代码：
//
//	cache:
//	  bins:
//	    default:
//	      driver: null   # 原来的驱动参数（如 connection）要一起删掉，null 驱动不接受任何参数
//
// 这样的 bin 上 Remember 每次都会调用 fn。按租户隔离的 bin 换成 null 驱动后，ctx 里仍然必须有租户 ID，
// 因为这个检查在 bin 里，和驱动无关。
package null

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/mcache"
)

// Name 是本驱动注册的名字。
const Name = "null"

func init() {
	mcache.Register(Name, factory)
}

// factory 创建 Store，有任何驱动参数都报错。
func factory(opts map[string]any, _ mcache.Env) (mcache.Store, error) {
	var o struct{}
	if err := mcache.DecodeOptions(opts, &o); err != nil {
		return nil, err
	}
	return New(), nil
}

// Store 什么都不存，实现 mcache.Store，零值可用，可以并发使用。
type Store struct{}

var _ mcache.Store = (*Store)(nil)

// New 创建 Store。
func New() *Store {
	return &Store{}
}

// Get 总是返回 mcache.ErrMiss。
func (*Store) Get(context.Context, string) ([]byte, error) {
	return nil, mcache.ErrMiss
}

// GetMulti 总是返回 nil，表示全部没命中。
func (*Store) GetMulti(context.Context, ...string) (map[string][]byte, error) {
	return nil, nil
}

// Set 什么也不做。
func (*Store) Set(context.Context, string, []byte, time.Duration) error {
	return nil
}

// SetMulti 什么也不做。
func (*Store) SetMulti(context.Context, map[string]mcache.Item) error {
	return nil
}

// Delete 什么也不做。
func (*Store) Delete(context.Context, ...string) error {
	return nil
}

// DeletePrefix 什么也不做。
func (*Store) DeletePrefix(context.Context, string) error {
	return nil
}

// Close 什么也不做。
func (*Store) Close() error {
	return nil
}
