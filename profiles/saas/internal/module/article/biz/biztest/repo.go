// Package biztest 提供 biz.ArticleRepo 的内存实现，给 service、entry 的单元测试用，不要在正式代码里引用。
// 缓存属于 data 层，由 data 包的集成测试覆盖。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
)

// ErrStorage 是 Repo 在 FailOn 指定的操作上默认返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Repo 是内存里的 biz.ArticleRepo，可以并发使用。不分租户：所有租户共用一份数据，租户隔离由数据层的集成测试检查。
type Repo struct {
	// FailOn 是要模拟故障的操作：list、get、create、update、delete，这个操作返回 Err；为空时都正常执行。
	FailOn string
	// Err 是 FailOn 的操作返回的错误，为 nil 时是 ErrStorage；比如设成 tenantdb.ErrUnknownTenant 模拟租户不存在。
	Err error

	mu     sync.Mutex
	items  map[uint64]biz.Article
	nextID uint64
	tenant string
}

var _ biz.ArticleRepo = (*Repo)(nil)

// Tenant 返回最后一次调用时 ctx 里的租户 ID，没有时返回空字符串；测试用它检查入口有没有把租户放进 ctx。
func (r *Repo) Tenant() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tenant
}

// begin 在每个方法开头调用：记下 ctx 里的租户 ID，op 是 FailOn 指定的操作时返回 Err（默认 ErrStorage）。
func (r *Repo) begin(ctx context.Context, op string) error {
	id, _ := mtenant.IDFromContext(ctx)
	r.mu.Lock()
	r.tenant = id
	r.mu.Unlock()
	if r.FailOn != op {
		return nil
	}
	if r.Err != nil {
		return r.Err
	}
	return ErrStorage
}

// NewRepo 创建 Repo，并按顺序插入 items（ID 从 1 开始）。
func NewRepo(items ...biz.Article) *Repo {
	r := &Repo{items: map[uint64]biz.Article{}}
	for _, a := range items {
		_ = r.Create(context.Background(), &a)
	}
	return r
}

// List 按 ID 倒序返回第 page 页的 size 篇文章，以及文章总数。
func (r *Repo) List(ctx context.Context, page, size int) ([]biz.Article, int64, error) {
	if err := r.begin(ctx, "list"); err != nil {
		return nil, 0, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	all := slices.SortedFunc(maps.Values(r.items), func(a, b biz.Article) int { return cmp.Compare(b.ID, a.ID) })
	start := min((page-1)*size, len(all))
	end := min(start+size, len(all))
	return all[start:end], int64(len(all)), nil
}

// Get 返回 ID 为 id 的文章，不存在时返回 biz.ErrNotFound。
func (r *Repo) Get(ctx context.Context, id uint64) (biz.Article, error) {
	if err := r.begin(ctx, "get"); err != nil {
		return biz.Article{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a, ok := r.items[id]
	if !ok {
		return biz.Article{}, biz.ErrNotFound
	}
	return a, nil
}

// Create 保存 a，填上 ID、CreatedAt、UpdatedAt。
func (r *Repo) Create(ctx context.Context, a *biz.Article) error {
	if err := r.begin(ctx, "create"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.nextID++
	a.ID = r.nextID
	a.CreatedAt = time.Now().Truncate(time.Millisecond)
	a.UpdatedAt = a.CreatedAt
	r.items[a.ID] = *a
	return nil
}

// Update 按 a.ID 替换文章，并把 a 更新成修改后的整篇文章；不存在时返回 biz.ErrNotFound。
func (r *Repo) Update(ctx context.Context, a *biz.Article) error {
	if err := r.begin(ctx, "update"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cur, ok := r.items[a.ID]
	if !ok {
		return biz.ErrNotFound
	}
	a.CreatedAt = cur.CreatedAt
	a.UpdatedAt = time.Now().Truncate(time.Millisecond)
	r.items[a.ID] = *a
	return nil
}

// Delete 删除 ID 为 id 的文章，不存在时返回 biz.ErrNotFound。
func (r *Repo) Delete(ctx context.Context, id uint64) error {
	if err := r.begin(ctx, "delete"); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, ok := r.items[id]; !ok {
		return biz.ErrNotFound
	}
	delete(r.items, id)
	return nil
}
