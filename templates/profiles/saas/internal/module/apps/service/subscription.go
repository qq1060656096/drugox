package service

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// InstalledAppOutput.UnavailableReason 的取值：开通了的应用现在为什么不能用。
const (
	ReasonDisabledByTenant      = "disabled_by_tenant"     // 租户自己禁用了
	ReasonExpired               = "expired"                // 到期了
	ReasonDisabledByPlatform    = "disabled_by_platform"   // 平台停用了应用
	ReasonDependencyUnavailable = "dependency_unavailable" // 它依赖的应用不能用
)

// DisableAppInput 是 DisableApp 的输入。
type DisableAppInput struct {
	// Code 是应用的编码。
	Code string `json:"-"`
	// Confirmed 表示知道依赖它的应用会跟着不能用，仍然要禁用。
	Confirmed bool `json:"confirmed"`
}

// GrantAppInput 是 GrantApp 的输入。
type GrantAppInput struct {
	// TenantCode 是给哪家租户开通。
	TenantCode string `json:"tenant_code"`
	// Code 是应用的编码。
	Code string `json:"code"`
	// ExpiresAt 是到期时间，nil 表示不到期。
	ExpiresAt *time.Time `json:"expires_at"`
}

// StoreAppOutput 是商店里当前租户看到的一个应用。Detail、DependsOn 只有详情里有。
type StoreAppOutput struct {
	Code       string             `json:"code"`
	Name       string             `json:"name"`
	Icon       string             `json:"icon"`
	Summary    string             `json:"summary"`
	ChargeType int8               `json:"charge_type"` // 1 免费，可以自己安装；2 收费，由平台开通
	Installed  bool               `json:"installed"`
	Detail     *string            `json:"detail,omitempty"`
	DependsOn  []DependencyOutput `json:"depends_on,omitempty"`
}

// DependencyOutput 是应用详情里它依赖的一个应用。
type DependencyOutput struct {
	Code      string `json:"code"`
	Name      string `json:"name"`
	Installed bool   `json:"installed"`
}

// ListStoreAppsOutput 是 ListStoreApps 的输出。
type ListStoreAppsOutput struct {
	Items []StoreAppOutput `json:"items"`
}

// InstalledAppOutput 是当前租户开通了的一个应用。
type InstalledAppOutput struct {
	Code       string     `json:"code"`
	Name       string     `json:"name"`
	Icon       string     `json:"icon"`
	ChargeType int8       `json:"charge_type"`
	AppStatus  int8       `json:"app_status"` // 应用的状态：2 上架，3 停售，4 停用
	Status     int8       `json:"status"`     // 这家租户：1 启用，2 禁用
	ExpiresAt  *time.Time `json:"expires_at"` // 不到期是 null
	CreatedAt  time.Time  `json:"created_at"` // 开通时间
	Available  bool       `json:"available"`  // 现在能不能用
	// UnavailableReason 是不能用的原因，见 ReasonXxx，能用时没有这一项。
	UnavailableReason string `json:"unavailable_reason,omitempty"`
}

// ListInstalledAppsOutput 是 ListInstalledApps 的输出。
type ListInstalledAppsOutput struct {
	Items []InstalledAppOutput `json:"items"`
}

// toStoreAppOutput 把 biz.Listing 转成 StoreAppOutput，不带详情。
func toStoreAppOutput(l *biz.Listing) StoreAppOutput {
	return StoreAppOutput{
		Code: l.App.Code, Name: l.App.Name, Icon: l.App.Icon, Summary: l.App.Summary,
		ChargeType: l.App.ChargeType, Installed: l.Subscription != nil,
	}
}

// toInstalledAppOutput 把开通了的 biz.Listing 转成 InstalledAppOutput。
func toInstalledAppOutput(l *biz.Listing) InstalledAppOutput {
	return InstalledAppOutput{
		Code: l.App.Code, Name: l.App.Name, Icon: l.App.Icon, ChargeType: l.App.ChargeType, AppStatus: l.App.Status,
		Status: l.Subscription.Status, ExpiresAt: l.Subscription.ExpiresAt, CreatedAt: l.Subscription.CreatedAt,
		Available: l.Unavailable == nil, UnavailableReason: unavailableReason(l.Unavailable),
	}
}

// unavailableReason 把 biz.Listing.Unavailable 转成 ReasonXxx，nil 是空串。
func unavailableReason(err error) string {
	if _, ok := errors.AsType[*biz.DependencyError](err); ok {
		return ReasonDependencyUnavailable // 要先认它：它包着被依赖应用的原因
	}
	switch {
	case errors.Is(err, biz.ErrSubscriptionDisabled):
		return ReasonDisabledByTenant
	case errors.Is(err, biz.ErrExpired):
		return ReasonExpired
	case errors.Is(err, biz.ErrAppDisabled):
		return ReasonDisabledByPlatform
	}
	return ""
}

// installedAppOutput 把 usecase 的返回转成 service 的返回。
func installedAppOutput(l *biz.Listing, err error) (*InstalledAppOutput, error) {
	if err != nil {
		return nil, err
	}
	out := toInstalledAppOutput(l)
	return &out, nil
}

// Tenants 按编号找租户（接口定义在使用方），tenants 模块的 biz.TenantUsecase 直接满足它。
type Tenants interface {
	// GetTenantByCode 返回编号是 code 的租户，没有时返回 tenants 模块的 biz.ErrNotFound。
	GetTenantByCode(ctx context.Context, code string) (*tenantsbiz.Tenant, error)
}

// SubscriptionService 是租户开通应用的应用层，在模块的 Boot 和 RequireApp 里创建。
// 除了 GrantApp，每个方法都只管 ctx 里那家租户。
type SubscriptionService struct {
	uc      *biz.SubscriptionUsecase
	tenants Tenants
}

// NewSubscriptionService 创建 SubscriptionService。
func NewSubscriptionService(uc *biz.SubscriptionUsecase, tenants Tenants) *SubscriptionService {
	return &SubscriptionService{uc: uc, tenants: tenants}
}

// ListStoreApps 列出商店里的应用，标明当前租户开通了哪些。
func (s *SubscriptionService) ListStoreApps(ctx context.Context) (*ListStoreAppsOutput, error) {
	var items []*biz.Listing
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		items, err = s.uc.ListStoreApps(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListStoreAppsOutput{Items: make([]StoreAppOutput, len(items))}
	for i, l := range items {
		out.Items[i] = toStoreAppOutput(l)
	}
	return out, nil
}

// GetStoreApp 返回商店里一个应用的详情。
func (s *SubscriptionService) GetStoreApp(ctx context.Context, code string) (*StoreAppOutput, error) {
	var l *biz.Listing
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		l, err = s.uc.GetStoreApp(ctx, code)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toStoreAppOutput(l)
	out.Detail = &l.App.Detail
	for _, dep := range l.DependsOn {
		out.DependsOn = append(out.DependsOn,
			DependencyOutput{Code: dep.App.Code, Name: dep.App.Name, Installed: dep.Subscription != nil})
	}
	return &out, nil
}

// InstallApp 给当前租户安装一个免费应用。
func (s *SubscriptionService) InstallApp(ctx context.Context, code string) (*InstalledAppOutput, error) {
	var listing *biz.Listing
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		listing, err = s.uc.InstallApp(ctx, code)
		return err
	})
	return installedAppOutput(listing, err)
}

// ListInstalledApps 列出当前租户开通了的应用。
func (s *SubscriptionService) ListInstalledApps(ctx context.Context) (*ListInstalledAppsOutput, error) {
	var items []*biz.Listing
	err := iscope.Public.Use(ctx, func(ctx context.Context) error {
		var err error
		items, err = s.uc.ListInstalledApps(ctx)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListInstalledAppsOutput{Items: make([]InstalledAppOutput, len(items))}
	for i, l := range items {
		out.Items[i] = toInstalledAppOutput(l)
	}
	return out, nil
}

// EnableApp 启用当前租户开通了的应用。
func (s *SubscriptionService) EnableApp(ctx context.Context, code string) (*InstalledAppOutput, error) {
	var listing *biz.Listing
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		listing, err = s.uc.EnableApp(ctx, code)
		return err
	})
	return installedAppOutput(listing, err)
}

// DisableApp 禁用当前租户开通了的应用。有启用着的应用依赖它而没确认时返回 *biz.DependentsError。
func (s *SubscriptionService) DisableApp(ctx context.Context, in *DisableAppInput) (*InstalledAppOutput, error) {
	var listing *biz.Listing
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		listing, err = s.uc.DisableApp(ctx, biz.DisableAppParams{Code: in.Code, Confirmed: in.Confirmed})
		return err
	})
	return installedAppOutput(listing, err)
}

// GrantApp 是平台给一家租户开通应用，或者改它的到期时间。
func (s *SubscriptionService) GrantApp(ctx context.Context, in *GrantAppInput) (*InstalledAppOutput, error) {
	p := biz.GrantAppParams{TenantCode: in.TenantCode, Code: in.Code, ExpiresAt: in.ExpiresAt}
	if err := p.Validate(ctx); err != nil {
		return nil, err
	}
	var listing *biz.Listing
	err := iscope.Public.Transaction(ctx, func(ctx context.Context) error {
		tenant, err := s.tenants.GetTenantByCode(ctx, p.TenantCode)
		if errors.Is(err, tenantsbiz.ErrNotFound) {
			return biz.ErrTenantNotFound
		}
		if err != nil {
			return err
		}
		ctx = mtenant.WithID(ctx, strconv.FormatUint(tenant.ID, 10))
		listing, err = s.uc.GrantApp(ctx, p)
		return err
	})
	return installedAppOutput(listing, err)
}

// CheckApp 检查当前租户现在能不能用应用 code，能用返回 nil。
func (s *SubscriptionService) CheckApp(ctx context.Context, code string) error {
	return iscope.Public.Use(ctx, func(ctx context.Context) error {
		return s.uc.CheckApp(ctx, code)
	})
}
