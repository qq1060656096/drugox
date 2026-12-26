// Package biztest 提供应用模块几个接口的内存实现：AppRepo 是 biz.AppRepo，SubscriptionRepo 是 biz.SubscriptionRepo，
// Tenants 是 biz.Tenants。给 biz、service、entry 的单元测试用，不要在正式代码里引用。
//
// SubscriptionRepo 和真的一样按 ctx 里的租户分开记录；和数据库有关的行为（列怎么存、唯一索引）由 data 包的测试覆盖。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

var (
	// ErrStorage 是 FailOn 指定的操作返回的错误，模拟数据库故障。
	ErrStorage = errors.New("storage unavailable")
	// ErrNoTenant 是 ctx 里没有租户时 SubscriptionRepo 返回的错误。
	ErrNoTenant = errors.New("no tenant in context")
)

// AppRepo 是内存里的 biz.AppRepo，可以并发使用。
type AppRepo struct {
	// FailOn 是要模拟故障的操作：save、update、find、list、dependencies、add-dependency、remove-dependency，
	// 这个操作返回 ErrStorage；为空时都正常执行。
	FailOn string

	mu   sync.Mutex
	apps []biz.App // 按 ID
	deps map[uint64][]uint64
}

var _ biz.AppRepo = (*AppRepo)(nil)

// NewAppRepo 创建 AppRepo，并按顺序放进 apps（ID 从 1 开始），状态、收费类型照给的值，不填默认值。
func NewAppRepo(apps ...biz.App) *AppRepo {
	r := &AppRepo{deps: map[uint64][]uint64{}}
	for _, a := range apps {
		a.ID = uint64(len(r.apps) + 1)
		r.apps = append(r.apps, a)
	}
	return r
}

// Depend 记下应用 code 依赖应用 dependsOn，不做任何检查，用来准备数据。两个应用要在 r 里。
func (r *AppRepo) Depend(code, dependsOn string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	a, dep := r.byCode(code), r.byCode(dependsOn)
	r.deps[a.ID] = append(r.deps[a.ID], dep.ID)
}

// byCode 返回编码是 code 的应用，没有时返回 nil。调用时要拿着锁。
func (r *AppRepo) byCode(code string) *biz.App {
	if i := slices.IndexFunc(r.apps, func(a biz.App) bool { return a.Code == code }); i >= 0 {
		return &r.apps[i]
	}
	return nil
}

// Save 保存 a 的副本，填上 ID 后返回；编码被占时返回 biz.ErrCodeTaken。
func (r *AppRepo) Save(_ context.Context, a *biz.App) (*biz.App, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byCode(a.Code) != nil {
		return nil, biz.ErrCodeTaken
	}
	c := *a
	c.ID = uint64(len(r.apps) + 1)
	r.apps = append(r.apps, c)
	return &c, nil
}

// Update 按 a.ID 替换应用，保留编码和 CreatedAt，返回修改后的整个应用；不存在时返回 biz.ErrNotFound。
func (r *AppRepo) Update(_ context.Context, a *biz.App) (*biz.App, error) {
	if r.FailOn == "update" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if a.ID == 0 || a.ID > uint64(len(r.apps)) {
		return nil, biz.ErrNotFound
	}
	cur := r.apps[a.ID-1]
	c := *a
	c.Code, c.CreatedAt, c.DependsOn = cur.Code, cur.CreatedAt, nil
	r.apps[a.ID-1] = c
	return &c, nil
}

// FindByCode 返回编码是 code 的应用的副本，不存在时返回 biz.ErrNotFound。
func (r *AppRepo) FindByCode(_ context.Context, code string) (*biz.App, error) {
	if r.FailOn == "find" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	a := r.byCode(code)
	if a == nil {
		return nil, biz.ErrNotFound
	}
	c := *a
	return &c, nil
}

// List 返回全部应用的副本，按 Sort 从小到大，一样时按 ID。
func (r *AppRepo) List(context.Context) ([]*biz.App, error) {
	if r.FailOn == "list" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	apps := make([]*biz.App, len(r.apps))
	for i, a := range r.apps {
		apps[i] = &a
	}
	slices.SortStableFunc(apps, func(a, b *biz.App) int { return cmp.Compare(a.Sort, b.Sort) })
	return apps, nil
}

// Dependencies 返回全部依赖的副本。
func (r *AppRepo) Dependencies(context.Context) (map[uint64][]uint64, error) {
	if r.FailOn == "dependencies" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	deps := make(map[uint64][]uint64, len(r.deps))
	for id, ids := range r.deps {
		deps[id] = slices.Clone(ids)
	}
	return deps, nil
}

// AddDependency 记下一条依赖，记过了时什么都不做。
func (r *AppRepo) AddDependency(_ context.Context, appID, dependsOnID uint64, _ time.Time) error {
	if r.FailOn == "add-dependency" {
		return ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !slices.Contains(r.deps[appID], dependsOnID) {
		r.deps[appID] = append(r.deps[appID], dependsOnID)
	}
	return nil
}

// RemoveDependency 删掉一条依赖，本来没有时什么都不做。
func (r *AppRepo) RemoveDependency(_ context.Context, appID, dependsOnID uint64) error {
	if r.FailOn == "remove-dependency" {
		return ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.deps[appID] = slices.DeleteFunc(r.deps[appID], func(id uint64) bool { return id == dependsOnID })
	return nil
}

// SubscriptionRepo 是内存里的 biz.SubscriptionRepo，按 ctx 里的租户分开记录，可以并发使用。
type SubscriptionRepo struct {
	// FailOn 是要模拟故障的操作：list、save、update，这个操作返回 ErrStorage；为空时都正常执行。
	FailOn string

	mu     sync.Mutex
	items  map[uint64][]biz.Subscription // 租户 ID → 开通记录，按开通的先后
	nextID uint64
}

var _ biz.SubscriptionRepo = (*SubscriptionRepo)(nil)

// NewSubscriptionRepo 创建一个没有开通记录的 SubscriptionRepo。
func NewSubscriptionRepo() *SubscriptionRepo {
	return &SubscriptionRepo{items: map[uint64][]biz.Subscription{}}
}

// tenant 返回 ctx 里的租户 ID，没有时返回 ErrNoTenant。
func tenant(ctx context.Context) (uint64, error) {
	id, err := mtenant.IDInt64(ctx)
	if err != nil {
		return 0, ErrNoTenant
	}
	return uint64(id), nil
}

// clone 返回 s 的副本，到期时间也复制一份。
func clone(s biz.Subscription) *biz.Subscription {
	if s.ExpiresAt != nil {
		s.ExpiresAt = new(*s.ExpiresAt)
	}
	return &s
}

// List 按开通的先后返回当前租户的全部开通记录。
func (r *SubscriptionRepo) List(ctx context.Context) ([]*biz.Subscription, error) {
	if r.FailOn == "list" {
		return nil, ErrStorage
	}
	id, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	items := make([]*biz.Subscription, len(r.items[id]))
	for i, s := range r.items[id] {
		items[i] = clone(s)
	}
	return items, nil
}

// Save 给当前租户记一条开通记录，填上 ID 后返回；开通过时返回 biz.ErrInstalled。
func (r *SubscriptionRepo) Save(ctx context.Context, s *biz.Subscription) (*biz.Subscription, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	id, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.items[id], func(c biz.Subscription) bool { return c.AppID == s.AppID }) {
		return nil, biz.ErrInstalled
	}
	c := *clone(*s)
	r.nextID++
	c.ID = r.nextID
	r.items[id] = append(r.items[id], c)
	return clone(c), nil
}

// Update 按 s.ID 改状态、到期时间和 UpdatedAt；当前租户没有这条记录时返回 biz.ErrNotInstalled。
func (r *SubscriptionRepo) Update(ctx context.Context, s *biz.Subscription) (*biz.Subscription, error) {
	if r.FailOn == "update" {
		return nil, ErrStorage
	}
	id, err := tenant(ctx)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	i := slices.IndexFunc(r.items[id], func(c biz.Subscription) bool { return c.ID == s.ID })
	if i < 0 {
		return nil, biz.ErrNotInstalled
	}
	cur := &r.items[id][i]
	cur.Status, cur.ExpiresAt, cur.UpdatedAt = s.Status, clone(*s).ExpiresAt, s.UpdatedAt
	return clone(*cur), nil
}

// Tenants 是内存里的 biz.Tenants：编号 → 租户 ID。
type Tenants map[string]uint64

var _ biz.Tenants = Tenants(nil)

// GetTenantByCode 返回编号是 code 的租户（不分大小写），没有时返回 tenants 模块的 biz.ErrNotFound。
func (t Tenants) GetTenantByCode(_ context.Context, code string) (*tenantsbiz.Tenant, error) {
	for c, id := range t {
		if strings.EqualFold(c, code) {
			return &tenantsbiz.Tenant{ID: id, Code: c}, nil
		}
	}
	return nil, tenantsbiz.ErrNotFound
}
