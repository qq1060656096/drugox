package biz

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// 开通记录的状态，写在 Subscription.Status 里，和表 tenant_app 的 status 列一样。租户自己改。
const (
	// SubscriptionEnabled 是启用，刚开通时是它。
	SubscriptionEnabled int8 = 1
	// SubscriptionDisabled 是禁用。
	SubscriptionDisabled int8 = 2
)

var (
	// ErrNotInstalled 表示当前租户没开通这个应用。
	ErrNotInstalled = errors.New("apps: not installed")
	// ErrInstalled 表示当前租户已经开通过了。SubscriptionRepo.Save 遇到开通过的返回它。
	ErrInstalled = errors.New("apps: already installed")
	// ErrPaid 表示应用是收费的，租户不能自己安装，要平台开通。
	ErrPaid = errors.New("apps: paid app, granted by the platform only")
	// ErrNotOnSale 表示应用没上架，平台不能给没开通过的租户新开通。
	ErrNotOnSale = errors.New("apps: app is not on sale")
	// ErrTenantNotFound 表示没有这个编号的租户。
	ErrTenantNotFound = errors.New("apps: tenant not found")
	// ErrSubscriptionDisabled 表示租户自己禁用了这个应用。
	ErrSubscriptionDisabled = errors.New("apps: disabled by the tenant")
	// ErrExpired 表示开通到期了。
	ErrExpired = errors.New("apps: subscription expired")
	// ErrAppDisabled 表示平台停用了这个应用。
	ErrAppDisabled = errors.New("apps: disabled by the platform")
)

// MissingDependenciesError 表示要开通的应用依赖着几个当前租户还没开通的应用。
type MissingDependenciesError struct {
	// Apps 是缺的应用。
	Apps []*App
}

// Error 返回错误说明，列出缺的应用的编码。
func (e *MissingDependenciesError) Error() string {
	return "apps: required apps are not installed: " + joinCodes(e.Apps)
}

// DependentsError 表示要禁用的应用还有启用着的应用依赖它：禁用它，那些应用也跟着不能用。
type DependentsError struct {
	// Apps 是会跟着不能用的应用。
	Apps []*App
}

// Error 返回错误说明，列出依赖它的应用的编码。
func (e *DependentsError) Error() string {
	return "apps: enabled apps depend on it: " + joinCodes(e.Apps)
}

// DependencyError 表示应用本身没问题，但它依赖的应用 App 现在不能用，所以它也不能用。
type DependencyError struct {
	// App 是不能用的那个被依赖应用。
	App *App
	// Err 是它为什么不能用。
	Err error
}

// Error 返回错误说明。
func (e *DependencyError) Error() string {
	return "apps: required app " + e.App.Code + " is unavailable: " + e.Err.Error()
}

// Unwrap 返回被依赖应用不能用的原因。
func (e *DependencyError) Unwrap() error { return e.Err }

// joinCodes 用 ", " 连接应用的编码。
func joinCodes(apps []*App) string {
	codes := make([]string, len(apps))
	for i, a := range apps {
		codes[i] = a.Code
	}
	return strings.Join(codes, ", ")
}

// Subscription 是一条开通记录：当前租户开通了哪个应用。
type Subscription struct {
	// ID 是开通记录的 ID，由 SubscriptionRepo 填上。
	ID uint64
	// AppID 是开通的应用。
	AppID uint64
	// Status 是状态：SubscriptionEnabled 或 SubscriptionDisabled。
	Status int8
	// ExpiresAt 是到期时间（UTC），nil 表示不到期。只有平台能改。
	ExpiresAt *time.Time
	// CreatedAt 是开通时间（UTC），精确到微秒。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（UTC），精确到微秒。
	UpdatedAt time.Time
}

// Listing 是一个应用在某家租户这里的样子。
type Listing struct {
	// App 是应用。
	App *App
	// Subscription 是开通记录，nil 表示没开通。
	Subscription *Subscription
	// Unavailable 表示开通了的应用现在为什么不能用，nil 表示能用；没开通时也是 nil。
	// 是 ErrSubscriptionDisabled、ErrExpired、ErrAppDisabled 或 *DependencyError。
	Unavailable error
	// DependsOn 是它直接依赖的应用，只有商店的详情填，里面的项只有 App 和 Subscription。
	DependsOn []*Listing
}

// SubscriptionRepo 是开通记录的存取接口（接口定义在使用方），data 包实现它。每个方法都只管 ctx 里那家租户的记录。
type SubscriptionRepo interface {
	// List 按开通的先后返回当前租户的全部开通记录。
	List(ctx context.Context) ([]*Subscription, error)
	// Save 给当前租户记一条开通记录，返回保存后的（填上 ID），不修改 s；开通过时返回 ErrInstalled。
	Save(ctx context.Context, s *Subscription) (*Subscription, error)
	// Update 按 s.ID 改状态、到期时间和 UpdatedAt，返回修改后的；当前租户没有这条记录时返回 ErrNotInstalled。
	Update(ctx context.Context, s *Subscription) (*Subscription, error)
}

// Tenants 按编号找租户（接口定义在使用方），tenants 模块的 biz.TenantUsecase 直接满足它。
type Tenants interface {
	// GetTenantByCode 返回编号是 code 的租户，没有时返回 tenants 模块的 biz.ErrNotFound。
	GetTenantByCode(ctx context.Context, code string) (*tenantsbiz.Tenant, error)
}

// DisableAppParams 是 SubscriptionUsecase.DisableApp 的参数。
type DisableAppParams struct {
	// Code 是应用的编码。
	Code string `json:"code" validate:"required"`
	// Confirmed 表示知道依赖它的应用会跟着不能用，仍然要禁用。
	Confirmed bool `json:"confirmed"`
}

// GrantAppParams 是 SubscriptionUsecase.GrantApp 的参数。
type GrantAppParams struct {
	// TenantCode 是给哪家租户开通，不分大小写。
	TenantCode string `json:"tenant_code" validate:"required"`
	// Code 是应用的编码。
	Code string `json:"code" validate:"required"`
	// ExpiresAt 是到期时间，nil 表示不到期。给过去的时间就是让它马上到期。
	ExpiresAt *time.Time `json:"expires_at"`
}

// SubscriptionUsecase 是开通应用的业务规则。除了 GrantApp，每个方法都只管 ctx 里那家租户。
//
// 商店里只有上架的应用。停售、停用的应用不在商店里，开通过它的租户在已开通的应用里照常看得到、能启用停用；
// 草稿租户都看不到。看不到的应用当作没有（ErrNotFound）。
//
// 开通了的应用能不能用，看四样：平台没停用它，租户没禁用它，没到期，它依赖的应用（直接的、隔几层的）也都能用。
type SubscriptionUsecase struct {
	options
	apps          AppRepo
	subscriptions SubscriptionRepo
	tenants       Tenants
}

// NewSubscriptionUsecase 创建 SubscriptionUsecase。
func NewSubscriptionUsecase(apps AppRepo, subscriptions SubscriptionRepo, tenants Tenants, opts ...Option) *SubscriptionUsecase {
	return &SubscriptionUsecase{options: newOptions(opts), apps: apps, subscriptions: subscriptions, tenants: tenants}
}

// view 是一次读出来的全部应用和当前租户的开通记录。
type view struct {
	*catalog
	installed []*Subscription          // 按开通的先后
	byApp     map[uint64]*Subscription // 应用 ID → 开通记录
	now       time.Time
}

// load 读出全部应用和当前租户的开通记录。
func (uc *SubscriptionUsecase) load(ctx context.Context) (*view, error) {
	c, err := loadCatalog(ctx, uc.apps)
	if err != nil {
		return nil, err
	}
	installed, err := uc.subscriptions.List(ctx)
	if err != nil {
		return nil, err
	}
	v := &view{catalog: c, installed: installed, byApp: make(map[uint64]*Subscription, len(installed)), now: uc.now()}
	for _, s := range installed {
		v.byApp[s.AppID] = s
	}
	return v, nil
}

// visible 报告应用 a 对当前租户存不存在：上架的，以及开通过的停售、停用应用。
func (v *view) visible(a *App) bool {
	switch a.Status {
	case StatusOnSale:
		return true
	case StatusOffSale, StatusDisabled:
		return v.byApp[a.ID] != nil
	}
	return false
}

// app 返回对当前租户存在的（见 visible）、编码是 code 的应用，没有时返回 ErrNotFound。
func (v *view) app(code string) (*App, error) {
	if a := v.find(code); a != nil && v.visible(a) {
		return a, nil
	}
	return nil, ErrNotFound
}

// subscribed 返回当前租户开通了的、编码是 code 的应用和开通记录：不存在返回 ErrNotFound，没开通返回 ErrNotInstalled。
func (v *view) subscribed(code string) (*App, *Subscription, error) {
	a, err := v.app(code)
	if err != nil {
		return nil, nil, err
	}
	s := v.byApp[a.ID]
	if s == nil {
		return nil, nil, ErrNotInstalled
	}
	return a, s, nil
}

// usable 检查当前租户现在能不能用应用 a，能用返回 nil。先看它自己，再一层层看它依赖的应用。
// seen 记着正在查的应用：库里万一有环，也能走完。
func (v *view) usable(a *App, seen map[uint64]bool) error {
	s := v.byApp[a.ID]
	switch {
	case s == nil || a.Status == StatusDraft:
		return ErrNotInstalled
	case a.Status == StatusDisabled:
		return ErrAppDisabled
	case s.Status != SubscriptionEnabled:
		return ErrSubscriptionDisabled
	case s.ExpiresAt != nil && !s.ExpiresAt.After(v.now):
		return ErrExpired
	}
	seen[a.ID] = true
	defer delete(seen, a.ID)
	for _, dep := range v.dependencies(a.ID) {
		if seen[dep.ID] {
			continue
		}
		if err := v.usable(dep, seen); err != nil {
			if de, ok := errors.AsType[*DependencyError](err); ok {
				return de // 说最里面那个不能用的应用
			}
			return &DependencyError{App: dep, Err: err}
		}
	}
	return nil
}

// listing 返回应用 a 在当前租户这里的样子，不带 DependsOn。
func (v *view) listing(a *App) *Listing {
	l := &Listing{App: a, Subscription: v.byApp[a.ID]}
	if l.Subscription != nil {
		l.Unavailable = v.usable(a, map[uint64]bool{})
	}
	return l
}

// detail 返回带着直接依赖的 listing。
func (v *view) detail(a *App) *Listing {
	l := v.listing(a)
	l.DependsOn = []*Listing{}
	for _, dep := range v.dependencies(a.ID) {
		l.DependsOn = append(l.DependsOn, &Listing{App: dep, Subscription: v.byApp[dep.ID]})
	}
	return l
}

// ListStoreApps 返回商店里的应用，即上架的应用，按应用的顺序；开通了的带着开通记录。
func (uc *SubscriptionUsecase) ListStoreApps(ctx context.Context) ([]*Listing, error) {
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	items := []*Listing{}
	for _, a := range v.apps {
		if a.Status == StatusOnSale {
			items = append(items, v.listing(a))
		}
	}
	return items, nil
}

// GetStoreApp 返回商店里应用 code 的详情，带着它直接依赖的应用；没有这个应用、或者它没上架时返回 ErrNotFound。
func (uc *SubscriptionUsecase) GetStoreApp(ctx context.Context, code string) (*Listing, error) {
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	a := v.find(code)
	if a == nil || a.Status != StatusOnSale {
		return nil, ErrNotFound
	}
	return v.detail(a), nil
}

// InstallApp 给当前租户安装一个免费的应用，返回装好后的样子。
//
// 看不到返回 ErrNotFound；开通过返回 ErrInstalled；收费的返回 ErrPaid；它直接依赖的应用有没开通的返回
// *MissingDependenciesError（只看开没开通，不看启用、到期）。
func (uc *SubscriptionUsecase) InstallApp(ctx context.Context, code string) (*Listing, error) {
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	a, err := v.app(code)
	if err != nil {
		return nil, err
	}
	switch {
	case v.byApp[a.ID] != nil:
		return nil, ErrInstalled
	case a.ChargeType != ChargeFree:
		return nil, ErrPaid
	}
	return uc.subscribe(ctx, v, a, nil)
}

// subscribe 给当前租户开通应用 a，到期时间是 expiresAt；它直接依赖的应用要都开通过。
func (uc *SubscriptionUsecase) subscribe(ctx context.Context, v *view, a *App, expiresAt *time.Time) (*Listing, error) {
	missing := slices.DeleteFunc(v.dependencies(a.ID), func(dep *App) bool { return v.byApp[dep.ID] != nil })
	if len(missing) > 0 {
		return nil, &MissingDependenciesError{Apps: missing}
	}
	s, err := uc.subscriptions.Save(ctx, &Subscription{
		AppID: a.ID, Status: SubscriptionEnabled, ExpiresAt: expiresAt, CreatedAt: v.now, UpdatedAt: v.now,
	})
	if err != nil {
		return nil, err
	}
	v.byApp[a.ID] = s
	return v.listing(a), nil
}

// ListInstalledApps 返回当前租户开通了的应用，按开通的先后。
func (uc *SubscriptionUsecase) ListInstalledApps(ctx context.Context) ([]*Listing, error) {
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	items := []*Listing{}
	for _, s := range v.installed {
		if a := v.byID[s.AppID]; a != nil && v.visible(a) {
			items = append(items, v.listing(a))
		}
	}
	return items, nil
}

// EnableApp 启用当前租户开通了的应用 code；本来就启用时什么都不改。不看它依赖的应用和到没到期。
// 看不到返回 ErrNotFound，没开通返回 ErrNotInstalled。
func (uc *SubscriptionUsecase) EnableApp(ctx context.Context, code string) (*Listing, error) {
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	a, s, err := v.subscribed(code)
	if err != nil {
		return nil, err
	}
	return uc.setStatus(ctx, v, a, s, SubscriptionEnabled)
}

// DisableApp 禁用当前租户开通了的应用 p.Code；本来就禁用时什么都不改。
//
// 有启用着的应用依赖它（直接的、隔几层的）而 p.Confirmed 是 false 时返回 *DependentsError，什么都不改。
// 禁用只改这一条记录：依赖它的应用自己的状态不动，它重新启用后它们又能用。
func (uc *SubscriptionUsecase) DisableApp(ctx context.Context, p DisableAppParams) (*Listing, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	a, s, err := v.subscribed(p.Code)
	if err != nil {
		return nil, err
	}
	if s.Status == SubscriptionEnabled && !p.Confirmed {
		if dependents := v.dependents(a.ID); len(dependents) > 0 {
			return nil, &DependentsError{Apps: dependents}
		}
	}
	return uc.setStatus(ctx, v, a, s, SubscriptionDisabled)
}

// dependents 返回当前租户开通着、启用着、直接或隔几层依赖应用 id 的应用。中间有一层没开通或禁用着时断在那里：
// 它后面的本来就不能用。
func (v *view) dependents(id uint64) []*App {
	found := map[uint64]bool{id: true}
	var apps []*App
	for queue := []uint64{id}; len(queue) > 0; queue = queue[1:] {
		for _, a := range v.apps {
			s := v.byApp[a.ID]
			if found[a.ID] || s == nil || s.Status != SubscriptionEnabled || !slices.Contains(v.deps[a.ID], queue[0]) {
				continue
			}
			found[a.ID] = true
			apps = append(apps, a)
			queue = append(queue, a.ID)
		}
	}
	return apps
}

// setStatus 把开通记录 s 改成 status，返回应用 a 改完后的样子。
func (uc *SubscriptionUsecase) setStatus(ctx context.Context, v *view, a *App, s *Subscription, status int8) (*Listing, error) {
	if s.Status != status {
		next := *s
		next.Status, next.UpdatedAt = status, v.now
		saved, err := uc.subscriptions.Update(ctx, &next)
		if err != nil {
			return nil, err
		}
		v.byApp[a.ID] = saved
	}
	return v.listing(a), nil
}

// GrantApp 是平台给一家租户开通应用，或者改它的到期时间，返回开通后的样子。免费、收费的应用都能开通。
// 它是平台的操作，不看 ctx 里的租户。
//
// 没开通过时：应用要上架（草稿返回 ErrDraft，停售、停用返回 ErrNotOnSale），它直接依赖的应用要都开通过
// （否则返回 *MissingDependenciesError）。开通过时只把到期时间改成 p.ExpiresAt，租户的启用、禁用不动，
// 停售、停用的应用也能改。
func (uc *SubscriptionUsecase) GrantApp(ctx context.Context, p GrantAppParams) (*Listing, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	t, err := uc.tenants.GetTenantByCode(ctx, p.TenantCode)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, ErrTenantNotFound
	}
	if err != nil {
		return nil, err
	}
	// 仓储按 ctx 里的租户读写，换成要开通的这一家
	ctx = mtenant.WithID(ctx, formatID(t.ID))
	v, err := uc.load(ctx)
	if err != nil {
		return nil, err
	}
	a := v.find(p.Code)
	if a == nil {
		return nil, ErrNotFound
	}
	if a.Status == StatusDraft {
		return nil, ErrDraft
	}
	var expiresAt *time.Time
	if p.ExpiresAt != nil {
		at := p.ExpiresAt.UTC().Truncate(time.Microsecond)
		expiresAt = &at
	}
	s := v.byApp[a.ID]
	if s == nil {
		if a.Status != StatusOnSale {
			return nil, ErrNotOnSale
		}
		return uc.subscribe(ctx, v, a, expiresAt)
	}
	next := *s
	next.ExpiresAt, next.UpdatedAt = expiresAt, v.now
	saved, err := uc.subscriptions.Update(ctx, &next)
	if err != nil {
		return nil, err
	}
	v.byApp[a.ID] = saved
	return v.listing(a), nil
}

// CheckApp 检查当前租户现在能不能用应用 code，能用返回 nil。
//
// 不能用时返回 ErrNotInstalled（没开通，或者没有这个应用）、ErrSubscriptionDisabled、ErrExpired、ErrAppDisabled
// 或 *DependencyError。
func (uc *SubscriptionUsecase) CheckApp(ctx context.Context, code string) error {
	v, err := uc.load(ctx)
	if err != nil {
		return err
	}
	a := v.find(code)
	if a == nil {
		return ErrNotInstalled
	}
	return v.usable(a, map[uint64]bool{})
}

// formatID 把租户 ID 写成 mtenant 认的样子。
func formatID(id uint64) string { return strconv.FormatUint(id, 10) }
