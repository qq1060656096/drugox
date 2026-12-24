// Package biztest 提供 biz.GoodsRepo 的内存实现，给 service、entry 的单元测试用，不要在正式代码里引用。
// 它只当一家租户用，不看 ctx；租户之间互相看不到由 data 包和 entry 包连库的测试检查。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/biz"
)

// ErrStorage 是 Repo 在 FailOn 指定的操作上返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Repo 是内存里的 biz.GoodsRepo，可以并发使用。
type Repo struct {
	// FailOn 是要模拟故障的操作：save、update、find、list、delete，这个操作返回 ErrStorage；为空时都正常执行。
	FailOn string

	mu     sync.Mutex
	items  map[uint64]biz.Goods
	nextID uint64
}

var _ biz.GoodsRepo = (*Repo)(nil)

// NewRepo 创建 Repo，并按顺序插入 items（ID 从 1 开始）。
func NewRepo(items ...biz.Goods) *Repo {
	r := &Repo{items: map[uint64]biz.Goods{}}
	for _, g := range items {
		_, _ = r.Save(context.Background(), &g)
	}
	return r
}

// Save 保存 g 的副本，填上 ID 后返回。
func (r *Repo) Save(_ context.Context, g *biz.Goods) (*biz.Goods, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := *g
	r.nextID++
	c.ID = r.nextID
	r.items[c.ID] = c
	return &c, nil
}

// Update 按 g.ID 替换商品，保留 CreatedAt，返回修改后的整个商品；不存在时返回 biz.ErrNotFound。
func (r *Repo) Update(_ context.Context, g *biz.Goods) (*biz.Goods, error) {
	if r.FailOn == "update" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.items[g.ID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	c := *g
	c.CreatedAt = cur.CreatedAt
	r.items[c.ID] = c
	return &c, nil
}

// FindByID 返回 ID 为 id 的商品的副本，不存在时返回 biz.ErrNotFound。
func (r *Repo) FindByID(_ context.Context, id uint64) (*biz.Goods, error) {
	if r.FailOn == "find" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	g, ok := r.items[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &g, nil
}

// List 按 ID 倒序返回第 page 页的 size 个商品，以及商品总数。
func (r *Repo) List(_ context.Context, page, size int) ([]*biz.Goods, int64, error) {
	if r.FailOn == "list" {
		return nil, 0, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := slices.SortedFunc(maps.Values(r.items), func(a, b biz.Goods) int { return cmp.Compare(b.ID, a.ID) })
	start := min((page-1)*size, len(all))
	end := min(start+size, len(all))
	items := make([]*biz.Goods, 0, end-start)
	for _, g := range all[start:end] {
		items = append(items, &g)
	}
	return items, int64(len(all)), nil
}

// Delete 删除 ID 为 id 的商品，不存在时返回 biz.ErrNotFound。
func (r *Repo) Delete(_ context.Context, id uint64) error {
	if r.FailOn == "delete" {
		return ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return biz.ErrNotFound
	}
	delete(r.items, id)
	return nil
}
