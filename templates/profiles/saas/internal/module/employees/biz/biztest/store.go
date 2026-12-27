// Package biztest 提供员工仓储和账号、角色、会话用例的内存实现，给 biz、service、entry 的单元测试用，
// 不要在正式代码里引用。它只当一家租户用，不看 ctx；租户之间互相看不到由 data 包和模块的测试连库检查。
package biztest

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// Store 开始时有的两个角色。
const (
	// AdminRole 是系统角色的 ID。
	AdminRole uint64 = 1
	// ClerkRole 是自定义角色“店员”的 ID。
	ClerkRole uint64 = 2
)

// ErrStorage 是 Store 在 FailOn 指定的操作上返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Store 是内存里的员工、账号和角色，可以并发使用。
type Store struct {
	// FailOn 是要模拟故障的操作：save、update、find、list、disable、enable、delete、roles（改角色）、
	// login（按登录名找账号）、accounts（按 ID 找账号）、account_roles（查账号的角色），这个操作返回 ErrStorage；
	// 为空时都正常执行。
	FailOn string
	// PasswordHashes 是 CreateInternal 收到的密码哈希，按账号 ID。
	PasswordHashes map[uint64]string

	mu        sync.Mutex
	employees map[uint64]biz.Employee
	accounts  map[uint64]accountbiz.Account
	roles     map[uint64]rolesbiz.Role
	assigned  map[uint64][]uint64 // 账号 ID → 分到的角色 ID
	nextID    uint64
	nextAcct  uint64
}

var _ biz.EmployeeRepo = (*Store)(nil)

// NewStore 创建只有 AdminRole、ClerkRole 两个角色、没有员工的 Store。
func NewStore() *Store {
	return &Store{
		PasswordHashes: map[uint64]string{},
		employees:      map[uint64]biz.Employee{},
		accounts:       map[uint64]accountbiz.Account{},
		roles: map[uint64]rolesbiz.Role{
			AdminRole: {ID: AdminRole, Type: rolesbiz.TypeSystem, Code: rolesbiz.CodeAdmin, Name: "Administrator"},
			ClerkRole: {ID: ClerkRole, Type: rolesbiz.TypeCustom, Code: "clerk", Name: "店员"},
		},
		assigned: map[uint64][]uint64{},
		// 账号和员工的 ID 错开，免得测试里拿错了也能通过
		nextAcct: 100,
	}
}

// Add 按 e 加一个员工和他的账号（启用的），返回填上 ID、AccountID 的员工；角色用 Assign 分。
func (s *Store) Add(e biz.Employee) biz.Employee {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.add(e)
}

// add 是不加锁的 Add。
func (s *Store) add(e biz.Employee) biz.Employee {
	s.nextID++
	s.nextAcct++
	e.ID, e.AccountID = s.nextID, s.nextAcct
	s.accounts[e.AccountID] = accountbiz.Account{
		ID:            e.AccountID,
		Type:          accountbiz.TypeInternal,
		LoginName:     e.LoginName,
		LoginNameType: e.LoginNameType,
		Code:          "00000001",
		Status:        accountbiz.StatusEnabled,
	}
	stored := e
	stored.AccountCode, stored.LoginName, stored.LoginNameType, stored.Status, stored.Roles = "", "", 0, 0, nil
	s.employees[e.ID] = stored
	return e
}

// Assign 把角色 roleIDs 分给账号 accountID，换掉它原来的；不检查角色存不存在。
func (s *Store) Assign(accountID uint64, roleIDs ...uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.assigned[accountID] = slices.Clone(roleIDs)
}

// DropAccount 只删掉账号，员工还在：模拟读员工和读账号之间员工被删掉。
func (s *Store) DropAccount(accountID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.accounts, accountID)
}

// CreateInternal 保存内部账号并返回带 ID 的副本。
func (s *Store) CreateInternal(_ context.Context, p accountbiz.CreateInternalParams) (*accountbiz.Account, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.FailOn == "save" {
		return nil, ErrStorage
	}
	if s.findLogin(p.LoginName) != nil {
		return nil, errors.New("duplicate login name")
	}
	a := accountbiz.NewInternalAccount(p)
	s.nextAcct++
	a.ID = s.nextAcct
	a.Code = "00000001"
	s.accounts[a.ID] = *a
	s.PasswordHashes[a.ID] = p.PasswordHash
	return a, nil
}

// Save 给已有账号保存员工资料。
func (s *Store) Save(_ context.Context, _ uint64, e *biz.Employee) (*biz.Employee, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.nextID++
	saved := *e
	saved.ID = s.nextID
	s.employees[saved.ID] = saved
	return &saved, nil
}

// Update 按 e.ID 替换姓名、手机号、邮箱、职务和 UpdatedAt。
func (s *Store) Update(_ context.Context, e *biz.Employee) (*biz.Employee, error) {
	if s.FailOn == "update" {
		return nil, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	c, ok := s.employees[e.ID]
	if !ok {
		return nil, biz.ErrNotFound
	}
	c.Name, c.Mobile, c.Email, c.Position, c.UpdatedAt = e.Name, e.Mobile, e.Email, e.Position, e.UpdatedAt
	s.employees[e.ID] = c
	return &c, nil
}

// FindByID 返回 ID 为 id 的员工的副本。
func (s *Store) FindByID(_ context.Context, id uint64) (*biz.Employee, error) {
	if s.FailOn == "find" {
		return nil, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	e, ok := s.employees[id]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return &e, nil
}

// List 按 ID 倒序返回第 page 页的 size 个员工和总数。
func (s *Store) List(_ context.Context, page, size int) ([]*biz.Employee, int64, error) {
	if s.FailOn == "list" {
		return nil, 0, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := slices.SortedFunc(maps.Keys(s.employees), func(a, b uint64) int { return cmp.Compare(b, a) })
	total := int64(len(ids))
	start := min((page-1)*size, len(ids))
	end := min(start+size, len(ids))
	items := make([]*biz.Employee, 0, end-start)
	for _, id := range ids[start:end] {
		e := s.employees[id]
		items = append(items, &e)
	}
	return items, total, nil
}

// LockAssignments 内存仓储不需要数据库行锁。
func (s *Store) LockAssignments(context.Context, uint64) error { return nil }

// IsAdmin 报告账号是否分到了管理员角色。
func (s *Store) IsAdmin(_ context.Context, id uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.assigned[id], AdminRole), nil
}

// Enabled 报告账号是否可用。
func (s *Store) Enabled(_ context.Context, _, id uint64) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.accounts[id].Status == accountbiz.StatusEnabled, nil
}

// SetStatus 更新账号状态。
func (s *Store) SetStatus(_ context.Context, _, id uint64, status int8, _ time.Time) error {
	if s.FailOn == "enable" && status == accountbiz.StatusEnabled || s.FailOn == "disable" && status == accountbiz.StatusDisabled {
		return ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.accounts[id]
	a.Status = status
	s.accounts[id] = a
	return nil
}

// Delete 清除员工资料。
func (s *Store) Delete(_ context.Context, id uint64, _ time.Time) error {
	if s.FailOn == "delete" {
		return ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.employees, id)
	return nil
}

// DeleteAccount 删除登录账号。
func (s *Store) DeleteAccount(_ context.Context, _, id uint64, _ time.Time) error {
	s.DropAccount(id)
	return nil
}

// RevokeAccount 模拟撤销登录。
func (s *Store) RevokeAccount(context.Context, uint64, uint64, time.Time) error {
	if s.FailOn == "revoke" {
		return ErrStorage
	}
	return nil
}

// RemoveAccount 清除账号的角色分配。
func (s *Store) RemoveAccount(_ context.Context, _, id uint64) error {
	s.Assign(id)
	return nil
}

// SetAccountRoles 替换账号角色。
func (s *Store) SetAccountRoles(_ context.Context, _, accountID uint64, roleIDs []uint64, _ time.Time) error {
	if s.FailOn == "roles" {
		return ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	ids := slices.Compact(slices.Sorted(slices.Values(roleIDs)))
	for _, id := range ids {
		if _, ok := s.roles[id]; !ok {
			return rolesbiz.ErrNotFound
		}
	}
	s.assigned[accountID] = ids
	return nil
}

// FindForLogin 按登录名找账号。
func (s *Store) FindForLogin(_ context.Context, loginName string) (*accountbiz.Account, error) {
	if s.FailOn == "login" {
		return nil, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a := s.findLogin(accountbiz.NormalizeLoginName(loginName))
	if a == nil {
		return nil, accountbiz.ErrNotFound
	}
	return a, nil
}

// findLogin 返回登录名是 loginName 的账号的副本，没有时返回 nil。
func (s *Store) findLogin(loginName string) *accountbiz.Account {
	for _, a := range s.accounts {
		if a.LoginName == loginName {
			return &a
		}
	}
	return nil
}

// ListAccounts 按一批 id 找账号。
func (s *Store) ListAccounts(_ context.Context, ids []uint64) ([]*accountbiz.Account, error) {
	if s.FailOn == "accounts" {
		return nil, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	accounts := []*accountbiz.Account{}
	for _, id := range slices.Sorted(slices.Values(ids)) {
		if a, ok := s.accounts[id]; ok {
			accounts = append(accounts, &a)
		}
	}
	return accounts, nil
}

// ListAccountRoles 返回各账号分到的角色，按角色 ID；没分角色的账号不在返回里。
func (s *Store) ListAccountRoles(_ context.Context, accountIDs []uint64) (map[uint64][]*rolesbiz.Role, error) {
	if s.FailOn == "account_roles" {
		return nil, ErrStorage
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[uint64][]*rolesbiz.Role{}
	for _, accountID := range accountIDs {
		for _, roleID := range slices.Sorted(slices.Values(s.assigned[accountID])) {
			if r, ok := s.roles[roleID]; ok {
				out[accountID] = append(out[accountID], &r)
			}
		}
	}
	return out, nil
}
