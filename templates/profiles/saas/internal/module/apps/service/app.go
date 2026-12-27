package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
)

// CreateAppInput 是 CreateApp 的输入，由 biz.NewApp 整理和校验。
type CreateAppInput struct {
	// Code 是编码：小写字母、数字、下划线，定了不能改。
	Code string `json:"code"`
	// Name 是名字。
	Name string `json:"name"`
	// Icon 是图标的地址。
	Icon string `json:"icon"`
	// Summary 是一句话简介。
	Summary string `json:"summary"`
	// Detail 是详细介绍。
	Detail string `json:"detail"`
	// Sort 是商店里排第几。
	Sort int `json:"sort"`
	// ChargeType 是收费类型：1 免费，2 收费，为 0 时是免费。
	ChargeType int8 `json:"charge_type"`
}

// UpdateAppInput 是 UpdateApp 的输入：指针是 nil 的项不改。
type UpdateAppInput struct {
	Code       string  `json:"code"`
	Name       *string `json:"name"`
	Icon       *string `json:"icon"`
	Summary    *string `json:"summary"`
	Detail     *string `json:"detail"`
	Sort       *int    `json:"sort"`
	ChargeType *int8   `json:"charge_type"`
}

// SetAppStatusInput 是 SetAppStatus 的输入。
type SetAppStatusInput struct {
	// Code 是应用的编码。
	Code string `json:"code"`
	// Status 是改成什么状态：2 上架，3 停售，4 停用。
	Status int8 `json:"status"`
}

// AddDependencyInput 是 AddDependency 的输入：应用 Code 依赖应用 DependsOn。
type AddDependencyInput struct {
	Code      string `json:"code"`
	DependsOn string `json:"depends_on"`
}

// RemoveDependencyInput 是 RemoveDependency 的输入：去掉应用 Code 对应用 DependsOn 的依赖。
type RemoveDependencyInput struct {
	Code      string `json:"code"`
	DependsOn string `json:"depends_on"`
}

// AppOutput 是平台看到的一个应用。
type AppOutput struct {
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	Icon       string    `json:"icon"`
	Summary    string    `json:"summary"`
	Detail     string    `json:"detail"`
	Sort       int       `json:"sort"`
	ChargeType int8      `json:"charge_type"` // 1 免费，2 收费
	Status     int8      `json:"status"`      // 1 草稿，2 上架，3 停售，4 停用
	DependsOn  []string  `json:"depends_on"`  // 直接依赖的应用的编码
	CreatedAt  time.Time `json:"created_at"`
	UpdatedAt  time.Time `json:"updated_at"`
}

// ListAppOutput 是 ListApp 的输出：全部应用。
type ListAppOutput struct {
	Items []AppOutput `json:"items"`
}

// toAppOutput 把 biz.App 转成 AppOutput。
func toAppOutput(a *biz.App) AppOutput {
	deps := a.DependsOn
	if deps == nil {
		deps = []string{}
	}
	return AppOutput{
		Code: a.Code, Name: a.Name, Icon: a.Icon, Summary: a.Summary, Detail: a.Detail, Sort: a.Sort,
		ChargeType: a.ChargeType, Status: a.Status, DependsOn: deps, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

// appOutput 把 usecase 的返回转成 service 的返回。
func appOutput(a *biz.App, err error) (*AppOutput, error) {
	if err != nil {
		return nil, err
	}
	out := toAppOutput(a)
	return &out, nil
}

// AppService 是平台管应用的应用层，在模块的 Boot 里创建，交给 entry 包的命令使用。
type AppService struct {
	uc *biz.AppUsecase
}

// NewAppService 创建 AppService。
func NewAppService(uc *biz.AppUsecase) *AppService {
	return &AppService{uc: uc}
}

// CreateApp 新建一个草稿状态的应用。编码被占时返回 biz.ErrCodeTaken。
func (s *AppService) CreateApp(ctx context.Context, in *CreateAppInput) (*AppOutput, error) {
	var app *biz.App
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		app, err = s.uc.CreateApp(ctx, biz.CreateAppParams{
			Code: in.Code, Name: in.Name, Icon: in.Icon, Summary: in.Summary, Detail: in.Detail,
			Sort: in.Sort, ChargeType: in.ChargeType,
		})
		return err
	})
	return appOutput(app, err)
}

// UpdateApp 改应用的展示信息和收费类型。
func (s *AppService) UpdateApp(ctx context.Context, in *UpdateAppInput) (*AppOutput, error) {
	var app *biz.App
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		app, err = s.uc.UpdateApp(ctx, biz.UpdateAppParams{
			Code: in.Code, Name: in.Name, Icon: in.Icon, Summary: in.Summary, Detail: in.Detail,
			Sort: in.Sort, ChargeType: in.ChargeType,
		})
		return err
	})
	return appOutput(app, err)
}

// SetAppStatus 把应用改成上架、停售或停用。
func (s *AppService) SetAppStatus(ctx context.Context, in *SetAppStatusInput) (*AppOutput, error) {
	var app *biz.App
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		app, err = s.uc.SetAppStatus(ctx, biz.SetAppStatusParams{Code: in.Code, Status: in.Status})
		return err
	})
	return appOutput(app, err)
}

// AddDependency 让一个草稿状态的应用依赖另一个应用。
func (s *AppService) AddDependency(ctx context.Context, in *AddDependencyInput) (*AppOutput, error) {
	var app *biz.App
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		app, err = s.uc.AddDependency(ctx, biz.DependencyParams{Code: in.Code, DependsOn: in.DependsOn})
		return err
	})
	return appOutput(app, err)
}

// RemoveDependency 去掉一个草稿状态的应用的依赖。
func (s *AppService) RemoveDependency(ctx context.Context, in *RemoveDependencyInput) (*AppOutput, error) {
	var app *biz.App
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		app, err = s.uc.RemoveDependency(ctx, biz.DependencyParams{Code: in.Code, DependsOn: in.DependsOn})
		return err
	})
	return appOutput(app, err)
}

// ListApp 列出全部应用。
func (s *AppService) ListApp(ctx context.Context) (*ListAppOutput, error) {
	var apps []*biz.App
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		apps, err = s.uc.ListApps(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListAppOutput{Items: make([]AppOutput, len(apps))}
	for i, a := range apps {
		out.Items[i] = toAppOutput(a)
	}
	return out, nil
}
