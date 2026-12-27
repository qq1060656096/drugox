package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
)

// Input 的 json 标签名是 HTTP 请求体的字段名。校验规则不写在这里：写在 biz 里同名的 Params 上，
// 如 CreateRoleInput 的规则在 biz.CreateRoleParams 上。

// CreateRoleInput 是 CreateRole 的输入。
type CreateRoleInput struct {
	// Code 是编码，去掉首尾空白、转成小写后 1 到 64 个字符，只能是小写字母、数字、下划线、横线，不能是 admin。
	Code string `json:"code"`
	// Name 是名字，去掉首尾空白后 1 到 64 个字符。
	Name string `json:"name"`
}

// UpdateRoleInput 是 UpdateRole 的输入：用 Code、Name 整体替换 ID 为 ID 的自定义角色。
type UpdateRoleInput struct {
	// ID 是要修改的角色的 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Code 是编码，要求同 CreateRoleInput。
	Code string `json:"code"`
	// Name 是名字。
	Name string `json:"name"`
}

// RoleOutput 是返回给调用方的一个角色。不带租户 ID。
type RoleOutput struct {
	// ID 是角色 ID。
	ID uint64 `json:"role_id"`
	// Type 是类型：1 系统角色，2 自定义角色，3 应用角色。
	Type int8 `json:"type"`
	// Code 是编码。
	Code string `json:"code"`
	// Name 是名字；系统角色的按请求的语言给。
	Name string `json:"name"`
	// CreatedAt 是创建时间（UTC）。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 是最后修改时间（UTC）。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListRoleOutput 是 ListRoles 的输出：全部角色，不分页。
type ListRoleOutput struct {
	// Items 是角色，系统角色在最前，没有时是空数组。
	Items []RoleOutput `json:"items"`
}

// toRoleOutput 把 biz.Role 转成 RoleOutput。两者字段相同，可以直接转换；
// 以后 biz.Role 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func toRoleOutput(r *biz.Role) RoleOutput { return RoleOutput(*r) }

// RoleService 是角色模块的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type RoleService struct {
	uc *biz.RoleUsecase
}

// NewRoleService 创建 RoleService。
func NewRoleService(uc *biz.RoleUsecase) *RoleService {
	return &RoleService{uc: uc}
}

// ListRoles 列出当前租户的全部角色。
func (s *RoleService) ListRoles(ctx context.Context) (*ListRoleOutput, error) {
	roles, err := iscope.Value(ctx, iscope.Public.Use, func(ctx context.Context) ([]*biz.Role, error) {
		return s.uc.ListRoles(ctx)
	})
	if err != nil {
		return nil, err
	}
	out := &ListRoleOutput{Items: make([]RoleOutput, 0, len(roles))}
	for _, r := range roles {
		out.Items = append(out.Items, toRoleOutput(r))
	}
	return out, nil
}

// GetRole 返回 ID 为 id 的角色。
func (s *RoleService) GetRole(ctx context.Context, id uint64) (*RoleOutput, error) {
	r, err := iscope.Value(ctx, iscope.Public.Use, func(ctx context.Context) (*biz.Role, error) {
		return s.uc.GetRole(ctx, id)
	})
	if err != nil {
		return nil, err
	}
	out := toRoleOutput(r)
	return &out, nil
}

// CreateRole 新建自定义角色，返回保存后的整个角色。in 不合法时返回 *mvalid.Error。
func (s *RoleService) CreateRole(ctx context.Context, in *CreateRoleInput) (*RoleOutput, error) {
	r, err := iscope.Value(ctx, iscope.Public.Transaction, func(ctx context.Context) (*biz.Role, error) {
		return s.uc.CreateRole(ctx, biz.CreateRoleParams{Code: in.Code, Name: in.Name})
	})
	if err != nil {
		return nil, err
	}
	out := toRoleOutput(r)
	return &out, nil
}

// UpdateRole 用 in 整体替换自定义角色，返回修改后的整个角色。in 不合法时返回 *mvalid.Error。
func (s *RoleService) UpdateRole(ctx context.Context, in *UpdateRoleInput) (*RoleOutput, error) {
	r, err := iscope.Value(ctx, iscope.Public.Transaction, func(ctx context.Context) (*biz.Role, error) {
		return s.uc.UpdateRole(ctx, biz.UpdateRoleParams{ID: in.ID, Code: in.Code, Name: in.Name})
	})
	if err != nil {
		return nil, err
	}
	out := toRoleOutput(r)
	return &out, nil
}

// DeleteRole 删除 ID 为 id 的自定义角色。
func (s *RoleService) DeleteRole(ctx context.Context, id uint64) error {
	return iscope.Public.Use(ctx, func(ctx context.Context) error {
		return s.uc.DeleteRole(ctx, id)
	})
}

// IsAdmin 报告当前租户的账号 accountID 是不是管理员。
func (s *RoleService) IsAdmin(ctx context.Context, accountID uint64) (bool, error) {
	return iscope.Value(ctx, iscope.Public.Use, func(ctx context.Context) (bool, error) {
		return s.uc.IsAdmin(ctx, accountID)
	})
}

// WithRoleDeleteTransaction 给 RoleRepo 的 Delete 加上公共库事务。
// 检查角色能否编辑后再开事务，保证锁住角色分配是事务的第一条语句。
func WithRoleDeleteTransaction(repo biz.RoleRepo) biz.RoleRepo {
	return &roleDeleteTx{RoleRepo: repo}
}

type roleDeleteTx struct {
	biz.RoleRepo
}

func (r *roleDeleteTx) Delete(ctx context.Context, id uint64) error {
	return iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		return r.RoleRepo.Delete(ctx, id)
	})
}
