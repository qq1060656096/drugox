//drugox:file crud

// Package biztest 提供 biz.ProductRepo 的内存实现，给 service、entry 的单元测试用，不要在正式代码里引用。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
)

// ErrStorage 是 Repo 在 FailOn 指定的操作上返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Repo 是内存里的 biz.ProductRepo，可以并发使用。
type Repo struct {
	// FailOn 是要模拟故障的操作：save、update、find、list、delete、purge，这个操作返回 ErrStorage；为空时都正常执行。
	FailOn string

	mu     sync.Mutex
	items  map[uint64]biz.Product
	nextID uint64
}

var _ biz.ProductRepo = (*Repo)(nil)

// NewRepo 创建 Repo，并按顺序插入 items（ID 从 1 开始）。
func NewRepo(items ...biz.Product) *Repo {
	r := &Repo{items: map[uint64]biz.Product{}}
	for _, p := range items {
		_, _ = r.Save(context.Background(), &p)
	}
	return r
}

// Save 保存 p 的副本，填上 ID、CreatedAt、UpdatedAt 后返回。
func (r *Repo) Save(_ context.Context, p *biz.Product) (*biz.Product, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := *p
	r.nextID++
	c.ID = r.nextID
	c.CreatedAt = time.Now().Truncate(time.Millisecond)
	c.UpdatedAt = c.CreatedAt
	r.items[c.ID] = c
	return &c, nil
}

// Update 按 p.ID 替换记录，返回修改后的整条记录；不存在时返回 biz.ErrNotFound。
func (r *Repo) Update(_ context.Context, p *biz.Product) (*biz.Product, error) {
	if r.FailOn == "update" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.items[p.ID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	c := *p
	c.CreatedAt = cur.CreatedAt
	c.UpdatedAt = time.Now().Truncate(time.Millisecond)
	r.items[c.ID] = c
	return &c, nil
}

// FindByID 返回 ID 为 id 的记录的副本，不存在时返回 biz.ErrNotFound。
func (r *Repo) FindByID(_ context.Context, id uint64) (*biz.Product, error) {
	if r.FailOn == "find" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	p, ok := r.items[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &p, nil
}

// List 按 ID 倒序返回第 page 页的 size 条记录，以及记录总数。
func (r *Repo) List(_ context.Context, page, size int) ([]*biz.Product, int64, error) {
	if r.FailOn == "list" {
		return nil, 0, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := slices.SortedFunc(maps.Values(r.items), func(a, b biz.Product) int { return cmp.Compare(b.ID, a.ID) })
	start := min((page-1)*size, len(all))
	end := min(start+size, len(all))
	items := make([]*biz.Product, 0, end-start)
	for _, p := range all[start:end] {
		items = append(items, &p)
	}
	return items, int64(len(all)), nil
}

// Delete 删除 ID 为 id 的记录，不存在时返回 biz.ErrNotFound。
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

//drugox:if job

// PurgeInactive 删除状态是停用、最后修改时间早于 before 的记录，返回删除的条数；不分批。
func (r *Repo) PurgeInactive(_ context.Context, before time.Time, _ int) (int64, error) {
	if r.FailOn == "purge" {
		return 0, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	var n int64
	for id, p := range r.items {
		if p.Status == biz.StatusInactive && p.UpdatedAt.Before(before) {
			delete(r.items, id)
			n++
		}
	}
	return n, nil
}

// SetUpdatedAt 把记录 id 的最后修改时间改成 at，测试清理停用记录时用。
func (r *Repo) SetUpdatedAt(id uint64, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	p := r.items[id]
	p.UpdatedAt = at
	r.items[id] = p
}

//drugox:end
