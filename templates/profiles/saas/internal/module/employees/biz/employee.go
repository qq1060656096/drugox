package biz

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// 分页的默认值：ListEmployeesParams 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
)

var (
	// ErrNotFound 表示当前租户没有这个员工：可能不存在、删了，或者是别家的，几种不区分。
	ErrNotFound = errors.New("employees: not found")
	// ErrLoginNameTaken 表示登录名被当前租户的别的内部账号占了。
	ErrLoginNameTaken = errors.New("employees: login name already taken")
	// ErrCannotChangeSelf 表示停用、删除、改角色的对象是操作人自己。
	ErrCannotChangeSelf = errors.New("employees: cannot disable, delete or change the roles of yourself")
	// ErrAdminRequired 表示操作人不是管理员，或者账号不能用了。
	ErrAdminRequired = errors.New("employees: only administrators can do this")
	// ErrRoleNotFound 表示要分的角色里有当前租户没有的。
	ErrRoleNotFound = errors.New("employees: role not found")
)

// 字段错误里的规则名（mvalid.FieldError 的 Rule），是 validate 标签写不了、本模块自己检查的几种。
// 意思和 validate 的某个标签一样的，就用那个标签的名字。
const (
	ruleMobile = "mobile" // mobile、login_name 不是合格的手机号
	ruleEmail  = "email"  // email、login_name 不是合格的邮箱
	ruleMin    = "min"    // password 不到 8 个字符
	ruleMax    = "max"    // password 超过 72 个字节
)

// Employee 是当前租户的一个员工，是业务对象：不带 json、validate 标签，新员工用 NewEmployee 造。
//
// AccountCode、LoginName、LoginNameType、Status、Roles 是账号和角色上的，不在员工表里：EmployeeRepo 返回的员工
// 这几项是空的，由 EmployeeService 批量查询后填上。
type Employee struct {
	// ID 是员工的唯一标识，新建时由 EmployeeRepo 填上。
	ID uint64
	// AccountID 是他登录用的账号的 ID，创建账号后由服务传入。
	AccountID uint64
	// AccountCode 是账号的编号，如 00000001。
	AccountCode string
	// LoginName 是登录名，整理过的，定了不改。
	LoginName string
	// LoginNameType 是登录名是哪一种：account 模块的 biz.LoginNameCustom、LoginNameMobile 或 LoginNameEmail。
	LoginNameType int8
	// Status 是账号的状态：account 模块的 biz.StatusEnabled 或 StatusDisabled。
	Status int8
	// Name 是姓名。
	Name string
	// Mobile 是手机号，整理过的，可以为空；只是联系方式。
	Mobile string
	// Email 是邮箱，小写，可以为空；只是联系方式。
	Email string
	// Position 是职务，可以为空。
	Position string
	// Roles 是账号分到的角色，系统角色在最前；没分角色时是空的。
	Roles []*rolesbiz.Role
	// CreatedAt 是创建时间（UTC），精确到微秒。
	CreatedAt time.Time
	// UpdatedAt 是员工资料的最后修改时间（UTC），精确到微秒；停用、启用、改角色不改它。
	UpdatedAt time.Time
}

// 参数类型的校验规则写在 validate 标签里；json 标签名是校验错误里的字段名，和 service 里对应的 Input 的一样。

// CreateEmployeeParams 是 NewEmployee 和 EmployeeUsecase.PrepareEmployee 的参数。
type CreateEmployeeParams struct {
	// LoginName 是登录名，必填，最长 128 个字符，整理办法见 NewEmployee。
	LoginName string `json:"login_name" validate:"required,max=128"`
	// Password 是密码，必填，原样使用，不去空白；长短的规则见 iauth.PasswordProblem。
	Password string `json:"password" validate:"required"`
	// Name 是姓名，去掉首尾空白后 1 到 64 个字符。
	Name string `json:"name" validate:"required,max=64"`
	// Mobile 是手机号，可以为空；写法见 icontact.Normalize。
	Mobile string `json:"mobile"`
	// Email 是邮箱，可以为空。
	Email string `json:"email"`
	// Position 是职务，可以为空，最长 128 个字符。
	Position string `json:"position" validate:"max=128"`
}

// UpdateEmployeeParams 是 EmployeeUsecase.UpdateEmployee 的参数：整体替换员工 ID 的姓名、手机号、邮箱和职务。
// 各项的要求和 CreateEmployeeParams 一样。登录名和密码不在这里改。
type UpdateEmployeeParams struct {
	// ID 是要修改的员工的 ID。
	ID uint64 `json:"-"`
	// Name 是姓名。
	Name string `json:"name" validate:"required,max=64"`
	// Mobile 是手机号。
	Mobile string `json:"mobile"`
	// Email 是邮箱。
	Email string `json:"email"`
	// Position 是职务。
	Position string `json:"position" validate:"max=128"`
}

// ListEmployeesParams 是 EmployeeUsecase.ListEmployees 的参数：分页的条件。
type ListEmployeesParams struct {
	// Page 是页码，1~1000000，为 0 时是 1。有上限是为了算偏移量 (Page-1)*Size 时不溢出。
	Page int `json:"page" validate:"omitempty,min=1,max=1000000"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// SetEmployeeRolesParams 指定要分给员工的角色。
type SetEmployeeRolesParams struct {
	// RoleIDs 是换成哪些角色，重复的只算一次。要传这一项，空数组是全摘掉；最多 100 个
	// （Oracle 的 IN 最多 1000 项）。
	RoleIDs []uint64 `json:"role_ids" validate:"required,max=100,dive,min=1,max=9223372036854775807"`
}

// CreateForAccountParams 是建员工要的内容，由调用方整理、校验好。
type CreateForAccountParams struct {
	// TenantID 是给哪家租户建，大于 0。
	TenantID uint64
	// AccountID 是他登录用的账号，同一个事务里或者之前已经建好的。
	AccountID uint64
	// Name 是姓名。
	Name string
	// Mobile 是手机号，用 icontact.Normalize 整理过的，可以为空。
	Mobile string
	// Email 是邮箱，小写，可以为空。
	Email string
	// Position 是职务，可以为空。
	Position string
	// Now 是现在的时间，写进创建时间和最后修改时间，存成 UTC、截到微秒。
	Now time.Time
}

// EmployeePage 是 EmployeeUsecase.ListEmployees 的返回：一页员工。
type EmployeePage struct {
	// Items 是这一页的员工。
	Items []*Employee
	// Total 是当前租户的员工总数。
	Total int64
	// Page 是页码，已经填上默认值。
	Page int
	// Size 是每页条数，已经填上默认值。
	Size int
}

// NewEmployee 按 p 造一个新员工，now 是创建时间：整理各项，再校验，不合法时返回 *mvalid.Error，
// 提示语用 ctx 里的语言翻译。返回的员工还没有 ID 和账号。
//
// 姓名、职务去掉首尾空白；手机号、邮箱不空时用 icontact 整理。登录名的整理办法和登录时一样，不然建了登不进去：
// 能按手机号整理的存整理后的手机号；否则去掉首尾空白，带 @ 的按邮箱整理，其余是自己起的名字；都转成小写。
// 密码只检查长短，不在返回的员工里。
func NewEmployee(ctx context.Context, p CreateEmployeeParams, now time.Time) (*Employee, error) {
	loginName, loginNameType, loginOK := normalizeLoginName(p.LoginName)
	p.LoginName = loginName
	p.Name, p.Position = strings.TrimSpace(p.Name), strings.TrimSpace(p.Position)
	p.Mobile, p.Email = strings.TrimSpace(p.Mobile), strings.TrimSpace(p.Email)

	fields, err := fieldsOf(ctx, p)
	if err != nil {
		return nil, err
	}
	if !loginOK {
		fields.add("login_name", ruleEmail, mlang.T(ctx, "Invalid email address"))
	}
	switch iauth.PasswordProblem(p.Password) {
	case iauth.PasswordTooShort:
		fields.add("password", ruleMin, mlang.T(ctx, "Password must be at least 8 characters"))
	case iauth.PasswordTooLong:
		fields.add("password", ruleMax, mlang.T(ctx, "Password is too long, at most 72 bytes"))
	}
	mobile, email := fields.contacts(ctx, p.Mobile, p.Email)
	if err := fields.err(); err != nil {
		return nil, err
	}
	return &Employee{
		LoginName:     p.LoginName,
		LoginNameType: loginNameType,
		Name:          p.Name,
		Mobile:        mobile,
		Email:         email,
		Position:      p.Position,
		CreatedAt:     now,
		UpdatedAt:     now,
	}, nil
}

// normalizeLoginName 整理登录名，返回整理后的值和它是哪一种。要和 oauth 模块登录时整理登录名的办法一致。
// 带 @ 却不是合格的邮箱时 ok 为 false。
func normalizeLoginName(raw string) (loginName string, loginNameType int8, ok bool) {
	if mobile, err := icontact.Normalize(icontact.Mobile, raw); err == nil {
		return mobile, accountbiz.LoginNameMobile, true
	}
	s := accountbiz.NormalizeLoginName(strings.TrimSpace(raw))
	if !strings.Contains(s, "@") {
		return s, accountbiz.LoginNameCustom, true
	}
	email, err := icontact.Normalize(icontact.Email, s)
	if err != nil {
		return s, accountbiz.LoginNameEmail, false
	}
	return email, accountbiz.LoginNameEmail, true
}

// fieldErrors 攒一次校验里的字段错误，一项只留第一个。
type fieldErrors []mvalid.FieldError

// fieldsOf 按 p 的 validate 标签校验，返回字段错误。
func fieldsOf(ctx context.Context, p any) (fieldErrors, error) {
	err := mvalid.Validate(ctx, p)
	if err == nil {
		return nil, nil
	}
	ve, ok := errors.AsType[*mvalid.Error](err)
	if !ok {
		return nil, err
	}
	return ve.Fields, nil
}

// add 记下 field 这一项的问题，这一项已经有问题时不再记。
func (f *fieldErrors) add(field, rule, message string) {
	if !slices.ContainsFunc(*f, func(e mvalid.FieldError) bool { return e.Field == field }) {
		*f = append(*f, mvalid.FieldError{Field: field, Rule: rule, Message: message})
	}
}

// contacts 整理手机号和邮箱，空的还是空的；格式不对的记下来。
func (f *fieldErrors) contacts(ctx context.Context, mobile, email string) (string, string) {
	if mobile != "" {
		normalized, err := icontact.Normalize(icontact.Mobile, mobile)
		if err != nil {
			f.add("mobile", ruleMobile, mlang.T(ctx, "Invalid mobile number"))
		}
		mobile = normalized
	}
	if email != "" {
		normalized, err := icontact.Normalize(icontact.Email, email)
		if err != nil {
			f.add("email", ruleEmail, mlang.T(ctx, "Invalid email address"))
		}
		email = normalized
	}
	return mobile, email
}

// err 有字段错误时返回 *mvalid.Error，没有时返回 nil。
func (f fieldErrors) err() error {
	if len(f) == 0 {
		return nil
	}
	return &mvalid.Error{Fields: f}
}

// EmployeeRepo 只读写员工资料。新建时租户 ID 由服务提供，其他操作从 ctx 取租户。
type EmployeeRepo interface {
	// Save 为已经创建的账号保存员工资料。
	Save(ctx context.Context, tenantID uint64, e *Employee) (*Employee, error)
	// Update 按 e.ID 替换姓名、手机号、邮箱、职务和 UpdatedAt，返回修改后的员工，不修改 e。
	Update(ctx context.Context, e *Employee) (*Employee, error)
	// FindByID 返回 ID 为 id 的员工。
	FindByID(ctx context.Context, id uint64) (*Employee, error)
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 个员工，以及员工总数。
	List(ctx context.Context, page, size int) ([]*Employee, int64, error)
	// Delete 软删除当前租户的员工。
	Delete(ctx context.Context, id uint64, now time.Time) error
}

// EmployeeUsecase 负责员工资料的校验和读写。
type EmployeeUsecase struct {
	repo  EmployeeRepo
	clock func() time.Time
}

// Option 是 NewEmployeeUsecase 的选项。
type Option func(*EmployeeUsecase)

// WithClock 把取当前时间的函数换成 now，默认是 time.Now；测试用它固定时间。
func WithClock(now func() time.Time) Option {
	return func(uc *EmployeeUsecase) { uc.clock = now }
}

// NewEmployeeUsecase 创建 EmployeeUsecase。
func NewEmployeeUsecase(repo EmployeeRepo, opts ...Option) *EmployeeUsecase {
	uc := &EmployeeUsecase{repo: repo, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// Now 返回当前时间（UTC），截到微秒，和表里时间列的精度一致。
func (uc *EmployeeUsecase) Now() time.Time { return uc.clock().UTC().Truncate(time.Microsecond) }

// PrepareEmployee 在开启事务前校验资料、计算密码哈希。哈希只交给账号用例，不写入员工资料。
func (uc *EmployeeUsecase) PrepareEmployee(ctx context.Context, p CreateEmployeeParams) (*Employee, string, error) {
	e, err := NewEmployee(ctx, p, uc.Now())
	if err != nil {
		return nil, "", err
	}
	hash, err := iauth.HashPasswordContext(ctx, p.Password)
	if err != nil {
		return nil, "", err
	}
	return e, hash, nil
}

// CreateForAccount 保存已校验的资料，账号由调用方在同一个事务里创建。
func (uc *EmployeeUsecase) CreateForAccount(ctx context.Context, p CreateForAccountParams) (*Employee, error) {
	now := p.Now.UTC().Truncate(time.Microsecond)
	e := &Employee{AccountID: p.AccountID, Name: p.Name, Mobile: p.Mobile, Email: p.Email, Position: p.Position, CreatedAt: now, UpdatedAt: now}
	return uc.repo.Save(ctx, p.TenantID, e)
}

// UpdateEmployee 用 p 整体替换员工 p.ID 的姓名、手机号、邮箱和职务，返回修改后的整个员工。
// p 不合法时返回 *mvalid.Error，员工不存在时返回 ErrNotFound。
func (uc *EmployeeUsecase) UpdateEmployee(ctx context.Context, p UpdateEmployeeParams) (*Employee, error) {
	p.Name, p.Position = strings.TrimSpace(p.Name), strings.TrimSpace(p.Position)
	p.Mobile, p.Email = strings.TrimSpace(p.Mobile), strings.TrimSpace(p.Email)
	fields, err := fieldsOf(ctx, p)
	if err != nil {
		return nil, err
	}
	mobile, email := fields.contacts(ctx, p.Mobile, p.Email)
	if err := fields.err(); err != nil {
		return nil, err
	}
	return uc.repo.Update(ctx, &Employee{
		ID: p.ID, Name: p.Name, Mobile: mobile, Email: email, Position: p.Position, UpdatedAt: uc.Now(),
	})
}

// GetEmployee 返回当前租户的员工资料。
func (uc *EmployeeUsecase) GetEmployee(ctx context.Context, id uint64) (*Employee, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListEmployees 按 ID 倒序（新的在前）返回 p 指定的一页员工和总数；p 没指定页码时是第 1 页，没指定每页条数时是 20 个。
// p 不合法时返回 *mvalid.Error。
func (uc *EmployeeUsecase) ListEmployees(ctx context.Context, p ListEmployeesParams) (*EmployeePage, error) {
	p.Page, p.Size = cmp.Or(p.Page, defaultPage), cmp.Or(p.Size, defaultSize)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	items, total, err := uc.repo.List(ctx, p.Page, p.Size)
	if err != nil {
		return nil, err
	}
	return &EmployeePage{Items: items, Total: total, Page: p.Page, Size: p.Size}, nil
}

// DeleteEmployee 删除当前租户的员工资料。
func (uc *EmployeeUsecase) DeleteEmployee(ctx context.Context, id uint64, now time.Time) error {
	return uc.repo.Delete(ctx, id, now)
}

// Validate 校验员工角色列表。
func (p SetEmployeeRolesParams) Validate(ctx context.Context) error {
	return mvalid.Validate(ctx, p)
}

// CheckOperator 要求操作人在取得角色分配锁后仍是可用的管理员。
func CheckOperator(admin, enabled bool) error {
	if !admin || !enabled {
		return ErrAdminRequired
	}
	return nil
}

// CheckChange 禁止对自己的账号执行停用、删除或重新分配角色。
func (e *Employee) CheckChange(operatorID uint64) error {
	if e.AccountID == operatorID {
		return ErrCannotChangeSelf
	}
	return nil
}
