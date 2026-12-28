// Package biztest 提供 biz.RoleRepo 的内存实现，给 biz、service、entry 的单元测试用，不要在正式代码里引用。
// 它只当一家租户用，不看 ctx；租户之间互相看不到由 data 包和模块的测试连库检查。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// ErrStorage 是 Repo 在 FailOn 指定的操作上返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Repo 是内存里的 biz.RoleRepo，可以并发使用。
type Repo struct {
	// FailOn 是要模拟故障的操作：save、update、find、list、delete、admin、accounts，这个操作返回 ErrStorage；
	// 为空时都正常执行。
	FailOn string

	mu       sync.Mutex
	items    map[uint64]biz.Role
	nextID   uint64
	assigned map[uint64][]uint64 // 账号 ID → 分到的角色 ID
}

var _ biz.RoleRepo = (*Repo)(nil)

// NewRepo 创建 Repo，并按顺序插入 roles（ID 从 1 开始）。
func NewRepo(roles ...biz.Role) *Repo {
	r := &Repo{items: map[uint64]biz.Role{}, assigned: map[uint64][]uint64{}}
	for _, role := range roles {
		if _, err := r.Save(context.Background(), &role); err != nil {
			panic(err)
		}
	}
	return r
}

// Assign 把角色 roleIDs 分给账号 accountID，换掉它原来的；不检查角色存不存在。
func (r *Repo) Assign(accountID uint64, roleIDs ...uint64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.assigned[accountID] = slices.Clone(roleIDs)
}

// Save 保存 role 的副本，填上 ID 后返回；编码被占时返回 biz.ErrCodeTaken。
func (r *Repo) Save(_ context.Context, role *biz.Role) (*biz.Role, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taken(role.Code, 0) {
		return nil, biz.ErrCodeTaken
	}
	c := *role
	r.nextID++
	c.ID = r.nextID
	r.items[c.ID] = c
	return &c, nil
}

// Update 按 role.ID 替换编码、名字和 UpdatedAt，返回修改后的整个角色。
func (r *Repo) Update(_ context.Context, role *biz.Role) (*biz.Role, error) {
	if r.FailOn == "update" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, ok := r.items[role.ID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	if r.taken(role.Code, role.ID) {
		return nil, biz.ErrCodeTaken
	}
	c.Code, c.Name, c.UpdatedAt = role.Code, role.Name, role.UpdatedAt
	r.items[c.ID] = c
	return &c, nil
}

// taken 报告编码 code 有没有被 exceptID 以外的角色用了。调用时已经拿着锁。
func (r *Repo) taken(code string, exceptID uint64) bool {
	for id, role := range r.items {
		if id != exceptID && role.Code == code {
			return true
		}
	}
	return false
}

// FindByID 返回角色 id 的副本。
func (r *Repo) FindByID(_ context.Context, id uint64) (*biz.Role, error) {
	if r.FailOn == "find" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	role, ok := r.items[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &role, nil
}

// List 返回全部角色的副本：系统角色在最前，其余按 ID。
func (r *Repo) List(context.Context) ([]*biz.Role, error) {
	if r.FailOn == "list" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.sorted(slices.Collect(maps.Keys(r.items))), nil
}

// sorted 返回 ids 里存在的角色的副本，系统角色在最前，其余按 ID。调用时已经拿着锁。
func (r *Repo) sorted(ids []uint64) []*biz.Role {
	roles := []*biz.Role{}
	for _, id := range ids {
		if role, ok := r.items[id]; ok {
			roles = append(roles, &role)
		}
	}
	rank := func(role *biz.Role) int {
		if role.Type == biz.TypeSystem {
			return 0
		}
		return 1
	}
	slices.SortFunc(roles, func(a, b *biz.Role) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), cmp.Compare(a.ID, b.ID))
	})
	return roles
}

// Delete 删除角色 id；还分给账号时返回 biz.ErrInUse。
func (r *Repo) Delete(_ context.Context, id uint64) error {
	if r.FailOn == "delete" {
		return ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ids := range r.assigned {
		if slices.Contains(ids, id) {
			return biz.ErrInUse
		}
	}
	if _, ok := r.items[id]; !ok {
		return biz.ErrNotFound
	}
	delete(r.items, id)
	return nil
}

// IsAdmin 报告账号 accountID 分没分系统角色。
func (r *Repo) IsAdmin(_ context.Context, accountID uint64) (bool, error) {
	if r.FailOn == "admin" {
		return false, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.ContainsFunc(r.assigned[accountID], func(id uint64) bool { return r.items[id].Type == biz.TypeSystem }), nil
}

// ListByAccounts 返回 accountIDs 里分了角色的账号各自的角色。
func (r *Repo) ListByAccounts(_ context.Context, accountIDs []uint64) (map[uint64][]*biz.Role, error) {
	if r.FailOn == "accounts" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[uint64][]*biz.Role{}
	for _, accountID := range accountIDs {
		if roles := r.sorted(r.assigned[accountID]); len(roles) > 0 {
			out[accountID] = roles
		}
	}
	return out, nil
}

// Lock 在内存仓储中无需加数据库锁。
func (r *Repo) Lock(context.Context, uint64) error { return nil }

// CreateAdmin 保存系统管理员角色。
func (r *Repo) CreateAdmin(ctx context.Context, _ uint64, role *biz.Role) (uint64, error) {
	saved, err := r.Save(ctx, role)
	if err != nil {
		return 0, err
	}
	return saved.ID, nil
}

// SetAccountRoles 检查并替换账号的角色。
func (r *Repo) SetAccountRoles(_ context.Context, _, accountID uint64, ids []uint64, _ time.Time) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, id := range ids {
		if _, ok := r.items[id]; !ok {
			return biz.ErrNotFound
		}
	}
	r.assigned[accountID] = slices.Compact(slices.Sorted(slices.Values(ids)))
	return nil
}

// RemoveAccount 清除账号分配的角色。
func (r *Repo) RemoveAccount(_ context.Context, _, accountID uint64) error {
	r.Assign(accountID)
	return nil
}

// CheckCode 检查除 exceptID 外的角色是否已占用编码。
func (r *Repo) CheckCode(_ context.Context, code string, exceptID uint64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.taken(code, exceptID) {
		return biz.ErrCodeTaken
	}
	return nil
}
