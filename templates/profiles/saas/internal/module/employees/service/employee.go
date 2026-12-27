package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
)

// Input 的 json 标签名是 HTTP 请求体的字段名。校验规则不写在这里：写在 biz 里同名的 Params 上，
// 如 CreateEmployeeInput 的规则在 biz.CreateEmployeeParams 上。

// CreateEmployeeInput 是 CreateEmployee 的输入。
type CreateEmployeeInput struct {
	// LoginName 是登录名：手机号、邮箱或者自己起的名字，必填，最长 128 个字符。
	LoginName string `json:"login_name"`
	// Password 是密码，必填，至少 8 个字符、最多 72 个字节。
	Password string `json:"password"`
	// Name 是姓名，去掉首尾空白后 1 到 64 个字符。
	Name string `json:"name"`
	// Mobile 是手机号，可以为空。
	Mobile string `json:"mobile"`
	// Email 是邮箱，可以为空。
	Email string `json:"email"`
	// Position 是职务，可以为空，最长 128 个字符。
	Position string `json:"position"`
}

// UpdateEmployeeInput 是 UpdateEmployee 的输入：整体替换员工 ID 的姓名、手机号、邮箱和职务。
type UpdateEmployeeInput struct {
	// ID 是要修改的员工的 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Name 是姓名，要求同 CreateEmployeeInput。
	Name string `json:"name"`
	// Mobile 是手机号。
	Mobile string `json:"mobile"`
	// Email 是邮箱。
	Email string `json:"email"`
	// Position 是职务。
	Position string `json:"position"`
}

// ListEmployeesInput 是 ListEmployees 的输入：分页的条件。
type ListEmployeesInput struct {
	// Page 是页码，1~1000000，为 0 时是 1。
	Page int `json:"page"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size"`
}

// DisableEmployeeInput 是 DisableEmployee 的输入。
type DisableEmployeeInput struct {
	// ID 是员工 ID，HTTP 接口取自路径。
	ID uint64 `json:"-"`
	// OperatorID 是操作人的账号 ID，取自登录的身份，不从请求里读。
	OperatorID uint64 `json:"-"`
}

// EnableEmployeeInput 是 EnableEmployee 的输入。
type EnableEmployeeInput struct {
	// ID 是员工 ID，HTTP 接口取自路径。
	ID uint64 `json:"-"`
	// OperatorID 是操作人的账号 ID，取自登录的身份，不从请求里读。
	OperatorID uint64 `json:"-"`
}

// DeleteEmployeeInput 是 DeleteEmployee 的输入。
type DeleteEmployeeInput struct {
	// ID 是员工 ID，HTTP 接口取自路径。
	ID uint64 `json:"-"`
	// OperatorID 是操作人的账号 ID，取自登录的身份，不从请求里读。
	OperatorID uint64 `json:"-"`
}

// SetEmployeeRolesInput 是 SetEmployeeRoles 的输入：把员工的角色整体换成 RoleIDs。
type SetEmployeeRolesInput struct {
	// ID 是员工 ID，HTTP 接口取自路径。
	ID uint64 `json:"-"`
	// OperatorID 是操作人的账号 ID，取自登录的身份，不从请求里读。
	OperatorID uint64 `json:"-"`
	// RoleIDs 是换成哪些角色，要传这一项，空数组是全摘掉，最多 100 个。
	RoleIDs []uint64 `json:"role_ids"`
}

// RoleOutput 是员工分到的一个角色。
type RoleOutput struct {
	// ID 是角色 ID。
	ID uint64 `json:"role_id"`
	// Code 是编码。
	Code string `json:"code"`
	// Name 是名字；系统角色的按请求的语言给。
	Name string `json:"name"`
}

// EmployeeOutput 是返回给调用方的一个员工。不带租户 ID。
type EmployeeOutput struct {
	// ID 是员工 ID。
	ID uint64 `json:"employee_id"`
	// AccountID 是他登录用的账号 ID。
	AccountID uint64 `json:"account_id"`
	// AccountCode 是账号的编号。
	AccountCode string `json:"account_code"`
	// LoginName 是登录名。
	LoginName string `json:"login_name"`
	// Status 是账号的状态：1 启用，2 停用。
	Status int8 `json:"status"`
	// Name 是姓名。
	Name string `json:"name"`
	// Mobile 是手机号，没有时是空串。
	Mobile string `json:"mobile"`
	// Email 是邮箱，没有时是空串。
	Email string `json:"email"`
	// Position 是职务，没有时是空串。
	Position string `json:"position"`
	// Roles 是分到的角色，系统角色在最前，没有时是空数组。
	Roles []RoleOutput `json:"roles"`
	// CreatedAt 是创建时间（UTC）。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 是员工资料的最后修改时间（UTC）。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListEmployeeOutput 是 ListEmployees 的输出：一页员工。
type ListEmployeeOutput struct {
	// Items 是这一页的员工，没有时是空数组。
	Items []EmployeeOutput `json:"items"`
	// Total 是当前租户的员工总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// toEmployeeOutput 把 biz.Employee 转成 EmployeeOutput。
func toEmployeeOutput(e *biz.Employee) EmployeeOutput {
	roles := make([]RoleOutput, 0, len(e.Roles))
	for _, r := range e.Roles {
		roles = append(roles, RoleOutput{ID: r.ID, Code: r.Code, Name: r.Name})
	}
	return EmployeeOutput{
		ID:          e.ID,
		AccountID:   e.AccountID,
		AccountCode: e.AccountCode,
		LoginName:   e.LoginName,
		Status:      e.Status,
		Name:        e.Name,
		Mobile:      e.Mobile,
		Email:       e.Email,
		Position:    e.Position,
		Roles:       roles,
		CreatedAt:   e.CreatedAt,
		UpdatedAt:   e.UpdatedAt,
	}
}

// output 把 usecase 的返回转成 Output，出错时原样返回。
func output(e *biz.Employee, err error) (*EmployeeOutput, error) {
	if err != nil {
		return nil, err
	}
	out := toEmployeeOutput(e)
	return &out, nil
}

// EmployeeService 是员工模块的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type EmployeeService struct {
	uc *biz.EmployeeUsecase
}

// NewEmployeeService 创建 EmployeeService。
func NewEmployeeService(uc *biz.EmployeeUsecase) *EmployeeService {
	return &EmployeeService{uc: uc}
}

// CreateEmployee 建员工和他的登录账号，返回保存后的整个员工。in 不合法时返回 *mvalid.Error。
func (s *EmployeeService) CreateEmployee(ctx context.Context, in *CreateEmployeeInput) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		e, hash, err := s.uc.PrepareEmployee(ctx, biz.CreateEmployeeParams{
			LoginName: in.LoginName,
			Password:  in.Password,
			Name:      in.Name,
			Mobile:    in.Mobile,
			Email:     in.Email,
			Position:  in.Position,
		})
		if err != nil {
			return err
		}
		var saved *biz.Employee
		err = iscope.Public.Transaction(ctx, func(ctx context.Context) error {
			var err error
			saved, err = s.uc.CreateEmployee(ctx, e, hash)
			return err
		})
		if err != nil {
			// 可能有人在校验后抢先注册了同名账号。回滚后复查，避免返回含手机号的唯一键错误。
			if taken := s.uc.CheckLoginName(ctx, e.LoginName); taken != nil {
				return taken
			}
			return err
		}
		employee, err = s.uc.EmployeeDetails(ctx, saved)
		return err
	})
	return output(employee, err)
}

// UpdateEmployee 用 in 整体替换员工资料，返回修改后的整个员工。in 不合法时返回 *mvalid.Error。
func (s *EmployeeService) UpdateEmployee(ctx context.Context, in *UpdateEmployeeInput) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		employee, err = s.uc.UpdateEmployee(ctx, biz.UpdateEmployeeParams{
			ID:       in.ID,
			Name:     in.Name,
			Mobile:   in.Mobile,
			Email:    in.Email,
			Position: in.Position,
		})
		return err
	})
	return output(employee, err)
}

// GetEmployee 返回 ID 为 id 的员工。
func (s *EmployeeService) GetEmployee(ctx context.Context, id uint64) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		employee, err = s.uc.GetEmployee(ctx, id)
		return err
	})
	return output(employee, err)
}

// ListEmployees 按 ID 倒序（新的在前）分页列出员工。in 不合法时返回 *mvalid.Error。
func (s *EmployeeService) ListEmployees(ctx context.Context, in *ListEmployeesInput) (*ListEmployeeOutput, error) {
	var page *biz.EmployeePage
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		page, err = s.uc.ListEmployees(ctx, biz.ListEmployeesParams{Page: in.Page, Size: in.Size})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListEmployeeOutput{Items: make([]EmployeeOutput, 0, len(page.Items)), Total: page.Total, Page: page.Page, Size: page.Size}
	for _, e := range page.Items {
		out.Items = append(out.Items, toEmployeeOutput(e))
	}
	return out, nil
}

// DisableEmployee 停用员工，返回改完的员工。
func (s *EmployeeService) DisableEmployee(ctx context.Context, in *DisableEmployeeInput) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		employee, err = s.uc.DisableEmployee(ctx, biz.DisableEmployeeParams{ID: in.ID, OperatorID: in.OperatorID})
		return err
	})
	return output(employee, err)
}

// EnableEmployee 启用员工，返回改完的员工。
func (s *EmployeeService) EnableEmployee(ctx context.Context, in *EnableEmployeeInput) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		employee, err = s.uc.EnableEmployee(ctx, biz.EnableEmployeeParams{ID: in.ID, OperatorID: in.OperatorID})
		return err
	})
	return output(employee, err)
}

// DeleteEmployee 删除员工和他的账号。
func (s *EmployeeService) DeleteEmployee(ctx context.Context, in *DeleteEmployeeInput) error {
	return iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		return s.uc.DeleteEmployee(ctx, biz.DeleteEmployeeParams{ID: in.ID, OperatorID: in.OperatorID})
	})
}

// SetEmployeeRoles 整体替换员工的角色，返回改完的员工。in 不合法时返回 *mvalid.Error。
func (s *EmployeeService) SetEmployeeRoles(ctx context.Context, in *SetEmployeeRolesInput) (*EmployeeOutput, error) {
	var employee *biz.Employee
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		employee, err = s.uc.SetEmployeeRoles(ctx, biz.SetEmployeeRolesParams{ID: in.ID, OperatorID: in.OperatorID, RoleIDs: in.RoleIDs})
		return err
	})
	return output(employee, err)
}
