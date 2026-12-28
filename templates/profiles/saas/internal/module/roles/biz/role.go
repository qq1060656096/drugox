package biz

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

// 角色的类型，写在 Role.Type 里，和表 tenant_role 的 type 列一样。
const (
	// TypeSystem 是系统角色：注册租户时建的管理员，不能改、不能删。
	TypeSystem int8 = 1
	// TypeCustom 是租户自己建的角色，只有它能改、能删。
	TypeCustom int8 = 2
	// TypeApp 是开通应用时带来的角色。现在还没有建它的代码。
	TypeApp int8 = 3
)

// 角色给哪一种账号用，和表 tenant_role 的 audience 列一样。
const (
	// AudienceInternal 是内部角色，分给内部账号。本模块只管内部角色。
	AudienceInternal int8 = 1
	// AudienceExternal 是外部角色。现在还没有建它的代码。
	AudienceExternal int8 = 2
)

// CodeAdmin 是系统角色的编码，自定义角色不能用。
const CodeAdmin = "admin"

var (
	// ErrNotFound 表示当前租户没有这个角色：可能不存在，也可能是别家的，两种不区分。RoleRepo 的实现找不到时返回它。
	ErrNotFound = errors.New("roles: not found")
	// ErrRoleWrite 表示角色写入失败，驱动无法确认是否为编码冲突。
	ErrRoleWrite = errors.New("roles: write failed")
	// ErrCodeTaken 表示编码已经被当前租户的别的角色用了。RoleRepo 的 Save、Update 返回它。
	ErrCodeTaken = errors.New("roles: role code already taken")
	// ErrNotEditable 表示角色不是自定义角色，不能改、不能删。
	ErrNotEditable = errors.New("roles: only custom roles can be changed or deleted")
	// ErrInUse 表示还有账号分着这个角色，不能删。RoleRepo 的 Delete 返回它。
	ErrInUse = errors.New("roles: role is still assigned to accounts")
)

// 字段错误里的规则名（mvalid.FieldError 的 Rule），是 validate 标签写不了、本模块自己检查的两种。
const (
	ruleFormat   = "format"   // code 里有小写字母、数字、下划线、横线以外的字符
	ruleReserved = "reserved" // code 是留给系统角色的 admin
)

// codeChars 匹配合格的角色编码里能用的字符。只收小写：有的数据库比较字符串时不分大小写。
var codeChars = regexp.MustCompile(`^[a-z0-9_-]*$`)

// Role 是当前租户的一个角色，是业务对象：不带 json、validate 标签，新的自定义角色用 NewRole 造。
type Role struct {
	// ID 是角色的唯一标识，新建时由 RoleRepo 填上。
	ID uint64
	// Type 是类型：TypeSystem、TypeCustom 或 TypeApp。
	Type int8
	// Code 是编码，同一个租户里不重复；系统角色的是 CodeAdmin。
	Code string
	// Name 是名字，给人看的。系统角色的不存库（RoleRepo 返回空串），由 RoleUsecase 按请求的语言填上。
	Name string
	// CreatedAt 是创建时间（UTC），精确到微秒。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（UTC），精确到微秒。
	UpdatedAt time.Time
}

// 参数类型的校验规则写在 validate 标签里；json 标签名是校验错误里的字段名，和 service 里对应的 Input 的一样。

// CreateRoleParams 是 NewRole 和 RoleUsecase.CreateRole 的参数。
type CreateRoleParams struct {
	// Code 是编码，去掉首尾空白、转成小写后 1 到 64 个字符，只能是小写字母、数字、下划线、横线，不能是 admin。
	Code string `json:"code" validate:"required,max=64"`
	// Name 是名字，去掉首尾空白后 1 到 64 个字符，可以和别的角色重名。
	Name string `json:"name" validate:"required,max=64"`
}

// UpdateRoleParams 是 RoleUsecase.UpdateRole 的参数：用 Code、Name 整体替换 ID 为 ID 的自定义角色。
// 两项的要求和 CreateRoleParams 一样。
type UpdateRoleParams struct {
	// ID 是要修改的角色的 ID。
	ID uint64 `json:"-"`
	// Code 是编码。
	Code string `json:"code" validate:"required,max=64"`
	// Name 是名字。
	Name string `json:"name" validate:"required,max=64"`
}

// NewRole 按 p 造一个新的自定义角色，now 是创建时间：整理编码和名字，再校验，不合法时返回 *mvalid.Error，
// 提示语用 ctx 里的语言翻译。返回的角色还没有 ID，由 RoleRepo 的 Save 填上。
func NewRole(ctx context.Context, p CreateRoleParams, now time.Time) (*Role, error) {
	p.Code, p.Name = normalizeCode(p.Code), strings.TrimSpace(p.Name)
	if err := check(ctx, p, p.Code); err != nil {
		return nil, err
	}
	return &Role{Type: TypeCustom, Code: p.Code, Name: p.Name, CreatedAt: now, UpdatedAt: now}, nil
}

// normalizeCode 把角色编码整理成保存的样子：去掉首尾空白，转成小写。
func normalizeCode(code string) string { return strings.ToLower(strings.TrimSpace(code)) }

// check 按 p 的 validate 标签校验，再检查整理过的编码 code 能用的字符和保留字。
// 有问题的项一次都列出来，一项只列一个问题。
func check(ctx context.Context, p any, code string) error {
	var fields []mvalid.FieldError
	if err := mvalid.Validate(ctx, p); err != nil {
		ve, ok := errors.AsType[*mvalid.Error](err)
		if !ok {
			return err
		}
		fields = ve.Fields
	}
	if !slices.ContainsFunc(fields, func(f mvalid.FieldError) bool { return f.Field == "code" }) {
		switch {
		case !codeChars.MatchString(code):
			fields = append(fields, mvalid.FieldError{Field: "code", Rule: ruleFormat,
				Message: mlang.T(ctx, "Role code can only contain lowercase letters, digits, underscores and hyphens")})
		case code == CodeAdmin:
			fields = append(fields, mvalid.FieldError{Field: "code", Rule: ruleReserved,
				Message: mlang.T(ctx, "Role code admin is reserved for the system role")})
		}
	}
	if len(fields) > 0 {
		return &mvalid.Error{Fields: fields}
	}
	return nil
}

// RoleRepo 是 RoleUsecase 需要的存取接口（接口定义在使用方），data 包实现它。
// 角色管理按 ctx 中的租户过滤，创建系统角色和修改分配时显式传入租户 ID。按 ID 操作时角色不存在、
// 或者是别家的，都返回 ErrNotFound。返回的系统角色 Name 是空串。
type RoleRepo interface {
	// Lock 锁住指定租户的角色分配，是修改已有分配时事务里的第一条语句。
	Lock(ctx context.Context, tenantID uint64) error
	// CreateAdmin 为新租户保存系统管理员角色。
	CreateAdmin(ctx context.Context, tenantID uint64, role *Role) (uint64, error)
	// SetAccountRoles 整体替换指定账号的角色。
	SetAccountRoles(ctx context.Context, tenantID, accountID uint64, roleIDs []uint64, now time.Time) error
	// RemoveAccount 清除指定账号的角色分配。
	RemoveAccount(ctx context.Context, tenantID, accountID uint64) error
	// CheckCode 检查当前租户的其他角色是否已占用编码。
	CheckCode(ctx context.Context, code string, exceptID uint64) error
	// Save 保存新角色 r，返回保存后的整个角色（填上 ID），不修改 r；编码被占时返回 ErrCodeTaken。
	Save(ctx context.Context, r *Role) (*Role, error)
	// Update 按 r.ID 替换编码、名字和 UpdatedAt，返回修改后的整个角色，不修改 r；编码被占时返回 ErrCodeTaken。
	Update(ctx context.Context, r *Role) (*Role, error)
	// FindByID 返回 ID 为 id 的角色。
	FindByID(ctx context.Context, id uint64) (*Role, error)
	// List 返回全部角色：系统角色在最前，其余按 ID 从小到大。
	List(ctx context.Context) ([]*Role, error)
	// Delete 删除 ID 为 id 的角色；还有账号分着它时返回 ErrInUse。删除和分配要串行，删掉的角色不会又分出去。
	Delete(ctx context.Context, id uint64) error
	// IsAdmin 报告账号 accountID 分没分系统角色。
	IsAdmin(ctx context.Context, accountID uint64) (bool, error)
	// ListByAccounts 返回 accountIDs 里各账号分到的角色，顺序和 List 一样；没分角色的账号不在返回里。
	ListByAccounts(ctx context.Context, accountIDs []uint64) (map[uint64][]*Role, error)
}

// RoleUsecase 是角色的业务规则：整理、校验参数，只有自定义角色能改、能删，系统角色的名字按请求的语言给。
// 参数没通过校验时返回 *mvalid.Error。
type RoleUsecase struct {
	repo  RoleRepo
	clock func() time.Time
}

// Option 是 NewRoleUsecase 的选项。
type Option func(*RoleUsecase)

// WithClock 把取当前时间的函数换成 now，默认是 time.Now；测试用它固定时间。
func WithClock(now func() time.Time) Option {
	return func(uc *RoleUsecase) { uc.clock = now }
}

// NewRoleUsecase 创建 RoleUsecase。
func NewRoleUsecase(repo RoleRepo, opts ...Option) *RoleUsecase {
	uc := &RoleUsecase{repo: repo, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// now 返回当前时间（UTC），截到微秒，和表里时间列的精度一致。
func (uc *RoleUsecase) now() time.Time { return uc.clock().UTC().Truncate(time.Microsecond) }

// ListRoles 返回当前租户的全部角色：系统角色在最前，其余按 ID 从小到大。
func (uc *RoleUsecase) ListRoles(ctx context.Context) ([]*Role, error) {
	roles, err := uc.repo.List(ctx)
	if err != nil {
		return nil, err
	}
	nameSystemRoles(ctx, roles)
	return roles, nil
}

// GetRole 返回 ID 为 id 的角色，不存在时返回 ErrNotFound。
func (uc *RoleUsecase) GetRole(ctx context.Context, id uint64) (*Role, error) {
	r, err := uc.repo.FindByID(ctx, id)
	if err != nil {
		return nil, err
	}
	nameSystemRoles(ctx, []*Role{r})
	return r, nil
}

// CreateRole 用 NewRole 按 p 造一个新的自定义角色并保存，返回保存后的整个角色。编码被占时返回 ErrCodeTaken。
func (uc *RoleUsecase) CreateRole(ctx context.Context, p CreateRoleParams) (*Role, error) {
	r, err := NewRole(ctx, p, uc.now())
	if err != nil {
		return nil, err
	}
	return uc.repo.Save(ctx, r)
}

// UpdateRole 用 p 整体替换角色 p.ID 的编码和名字，返回修改后的整个角色。角色不存在时返回 ErrNotFound，
// 不是自定义角色时返回 ErrNotEditable（这时不看 p 的内容），p 不合法时返回 *mvalid.Error，编码被占时返回 ErrCodeTaken。
func (uc *RoleUsecase) UpdateRole(ctx context.Context, p UpdateRoleParams) (*Role, error) {
	role, err := uc.repo.FindByID(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	if err := role.checkEditable(); err != nil {
		return nil, err
	}
	p.Code, p.Name = normalizeCode(p.Code), strings.TrimSpace(p.Name)
	if err := check(ctx, p, p.Code); err != nil {
		return nil, err
	}
	return uc.repo.Update(ctx, &Role{ID: p.ID, Type: TypeCustom, Code: p.Code, Name: p.Name, UpdatedAt: uc.now()})
}

// DeleteRole 删除调用方在事务前读到的角色。角色的类型建好后不会改变。
// 这里不再查库，确保删除时先锁住角色分配。
func (uc *RoleUsecase) DeleteRole(ctx context.Context, role *Role) error {
	if err := role.checkEditable(); err != nil {
		return err
	}
	return uc.repo.Delete(ctx, role.ID)
}

// checkEditable 只允许修改或删除自定义角色。
func (r *Role) checkEditable() error {
	if r.Type != TypeCustom {
		return ErrNotEditable
	}
	return nil
}

// IsAdmin 报告当前租户的账号 accountID 是不是管理员，也就是分没分系统角色。
func (uc *RoleUsecase) IsAdmin(ctx context.Context, accountID uint64) (bool, error) {
	return uc.repo.IsAdmin(ctx, accountID)
}

// ListAccountRoles 返回当前租户 accountIDs 里各账号分到的角色，系统角色在最前，其余按 ID；没分角色的账号不在返回里。
func (uc *RoleUsecase) ListAccountRoles(ctx context.Context, accountIDs []uint64) (map[uint64][]*Role, error) {
	byAccount, err := uc.repo.ListByAccounts(ctx, accountIDs)
	if err != nil {
		return nil, err
	}
	for _, roles := range byAccount {
		nameSystemRoles(ctx, roles)
	}
	return byAccount, nil
}

// nameSystemRoles 给 roles 里的系统角色填上名字，用 ctx 里的语言。
func nameSystemRoles(ctx context.Context, roles []*Role) {
	for _, r := range roles {
		if r.Type == TypeSystem {
			r.Name = mlang.T(ctx, "Administrator")
		}
	}
}

// LockAssignments 锁住租户的角色分配。修改已有分配时必须在事务的第一条查询之前调用。
func (uc *RoleUsecase) LockAssignments(ctx context.Context, tenantID uint64) error {
	return uc.repo.Lock(ctx, tenantID)
}

// CreateAdmin 为刚创建的租户建立系统管理员角色，返回角色 ID。
func (uc *RoleUsecase) CreateAdmin(ctx context.Context, tenantID uint64, now time.Time) (uint64, error) {
	now = now.UTC().Truncate(time.Microsecond)
	role := &Role{Type: TypeSystem, Code: CodeAdmin, CreatedAt: now, UpdatedAt: now}
	return uc.repo.CreateAdmin(ctx, tenantID, role)
}

// SetAccountRoles 给账号重新分配角色。新建租户首次分配时不用加锁。
func (uc *RoleUsecase) SetAccountRoles(ctx context.Context, tenantID, accountID uint64, roleIDs []uint64, now time.Time) error {
	return uc.repo.SetAccountRoles(ctx, tenantID, accountID, roleIDs, now)
}

// RemoveAccount 删除账号的全部角色分配。
func (uc *RoleUsecase) RemoveAccount(ctx context.Context, tenantID, accountID uint64) error {
	return uc.repo.RemoveAccount(ctx, tenantID, accountID)
}

// ResolveWriteError 在写入事务回滚后复查编码。无法确认冲突时保留原错误。
func (uc *RoleUsecase) ResolveWriteError(ctx context.Context, err error, code string, exceptID uint64) error {
	if errors.Is(err, ErrRoleWrite) && errors.Is(uc.repo.CheckCode(ctx, normalizeCode(code), exceptID), ErrCodeTaken) {
		return ErrCodeTaken
	}
	return err
}
