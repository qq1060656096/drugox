package biz

import (
	"cmp"
	"context"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

// 收费类型，写在 App.ChargeType 里，和表 app 的 charge_type 列一样。
const (
	// ChargeFree 是免费：租户自己安装。
	ChargeFree int8 = 1
	// ChargePaid 是收费：只能由平台开通。
	ChargePaid int8 = 2
)

// 应用的状态，写在 App.Status 里，和表 app 的 status 列一样。
const (
	// StatusDraft 是草稿：租户看不到；只有这时能改依赖。新建的应用是草稿，上架以后回不到草稿。
	StatusDraft int8 = 1
	// StatusOnSale 是上架：租户在商店里看得到、能开通。
	StatusOnSale int8 = 2
	// StatusOffSale 是停售：不再新开通，已经开通的租户照常使用。
	StatusOffSale int8 = 3
	// StatusDisabled 是停用：不再新开通，已经开通的租户也不能用。
	StatusDisabled int8 = 4
)

var (
	// ErrNotFound 表示没有这个应用。对租户来说，草稿、没开通过的停售和停用应用也是没有；商店里只有上架的。
	// AppRepo 的实现找不到时返回它。
	ErrNotFound = errors.New("apps: not found")
	// ErrCodeTaken 表示编码已经被别的应用用了。AppRepo.Save 返回它。
	ErrCodeTaken = errors.New("apps: app code already taken")
	// ErrDraft 表示应用还是草稿，不能停售、停用、给租户开通。
	ErrDraft = errors.New("apps: app is a draft")
	// ErrNotDraft 表示应用不是草稿了，不能改依赖。
	ErrNotDraft = errors.New("apps: only the dependencies of a draft app can be changed")
	// ErrDependencyDraft 表示要上架的应用依赖着一个还是草稿的应用：租户开通不了那个，也就开通不了这个。
	ErrDependencyDraft = errors.New("apps: app depends on a draft app")
	// ErrDependencyCycle 表示这样依赖会绕成一圈，依赖自己也算。
	ErrDependencyCycle = errors.New("apps: dependency cycle")
)

// ruleFormat 是字段错误里的规则名：code 里有小写字母、数字、下划线以外的字符。
const ruleFormat = "format"

// codeChars 匹配合格的应用编码里能用的字符。只收小写：有的数据库比较字符串时不分大小写。
var codeChars = regexp.MustCompile(`^[a-z0-9_]*$`)

// App 是一个应用，是业务对象：租户开通的单位。新的应用用 NewApp 造。
type App struct {
	// ID 是应用的唯一标识，新建时由 AppRepo 填上。
	ID uint64
	// Code 是编码：全平台不重复，小写字母、数字、下划线，定了不能改。
	Code string
	// Name 是名字，给人看的。
	Name string
	// Icon 是图标的地址，空串表示用默认图标。
	Icon string
	// Summary 是一句话简介，商店列表里显示。
	Summary string
	// Detail 是详细介绍，商店详情页显示，空串表示没写。
	Detail string
	// Sort 是商店里排第几，小的在前。
	Sort int
	// ChargeType 是收费类型：ChargeFree 或 ChargePaid。
	ChargeType int8
	// Status 是状态：StatusDraft、StatusOnSale、StatusOffSale 或 StatusDisabled。
	Status int8
	// DependsOn 是它直接依赖的应用的编码，按编码排。由 AppUsecase 填，不存在表 app 里。
	DependsOn []string
	// CreatedAt 是创建时间（UTC），精确到微秒。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（UTC），精确到微秒。
	UpdatedAt time.Time
}

// CreateAppParams 是 NewApp 和 AppUsecase.CreateApp 的参数。json 标签名是校验错误里的字段名。
type CreateAppParams struct {
	// Code 是编码，去掉首尾空白后必填，最长 64 个字符，只能是小写字母、数字、下划线。
	Code string `json:"code" validate:"required,max=64"`
	// Name 是名字，去掉首尾空白后必填，最长 64 个字符。
	Name string `json:"name" validate:"required,max=64"`
	// Icon 是图标的地址，最长 255 个字符。
	Icon string `json:"icon" validate:"max=255"`
	// Summary 是一句话简介，最长 128 个字符。
	Summary string `json:"summary" validate:"max=128"`
	// Detail 是详细介绍，最长 10000 个字符。
	Detail string `json:"detail" validate:"max=10000"`
	// Sort 是商店里排第几，0~1000000。
	Sort int `json:"sort" validate:"min=0,max=1000000"`
	// ChargeType 是收费类型：1 免费，2 收费，为 0 时是免费。
	ChargeType int8 `json:"charge_type" validate:"omitempty,oneof=1 2"`
}

// NewApp 按 p 造一个草稿状态的新应用，now 是创建时间：去掉各项首尾的空白，没指定收费类型时是免费。
// 不合法时返回 *mvalid.Error，提示语用 ctx 里的语言翻译。返回的应用还没有 ID，由 AppRepo 的 Save 填上。
func NewApp(ctx context.Context, p CreateAppParams, now time.Time) (*App, error) {
	p.Code, p.Name = strings.TrimSpace(p.Code), strings.TrimSpace(p.Name)
	p.Icon, p.Summary, p.Detail = strings.TrimSpace(p.Icon), strings.TrimSpace(p.Summary), strings.TrimSpace(p.Detail)
	p.ChargeType = cmp.Or(p.ChargeType, ChargeFree)

	var fields []mvalid.FieldError
	if err := mvalid.Validate(ctx, p); err != nil {
		var ve *mvalid.Error
		if !errors.As(err, &ve) {
			return nil, err
		}
		fields = ve.Fields
	}
	if !codeChars.MatchString(p.Code) && !slices.ContainsFunc(fields, func(f mvalid.FieldError) bool { return f.Field == "code" }) {
		fields = append(fields, mvalid.FieldError{Field: "code", Rule: ruleFormat,
			Message: mlang.T(ctx, "App code can only contain lowercase letters, digits and underscores")})
	}
	if len(fields) > 0 {
		return nil, &mvalid.Error{Fields: fields}
	}
	return &App{
		Code: p.Code, Name: p.Name, Icon: p.Icon, Summary: p.Summary, Detail: p.Detail, Sort: p.Sort,
		ChargeType: p.ChargeType, Status: StatusDraft, CreatedAt: now, UpdatedAt: now,
	}, nil
}

// UpdateAppParams 是 AppUsecase.UpdateApp 的参数：改应用 Code 的展示信息和收费类型，指针是 nil 的项不改。
// 各项的要求和 CreateAppParams 一样。
type UpdateAppParams struct {
	// Code 是要改哪个应用，编码本身不能改。
	Code       string  `json:"code" validate:"required"`
	Name       *string `json:"name" validate:"omitnil,min=1,max=64"`
	Icon       *string `json:"icon" validate:"omitnil,max=255"`
	Summary    *string `json:"summary" validate:"omitnil,max=128"`
	Detail     *string `json:"detail" validate:"omitnil,max=10000"`
	Sort       *int    `json:"sort" validate:"omitnil,min=0,max=1000000"`
	ChargeType *int8   `json:"charge_type" validate:"omitnil,oneof=1 2"`
}

// SetAppStatusParams 是 AppUsecase.SetAppStatus 的参数。
type SetAppStatusParams struct {
	// Code 是应用的编码。
	Code string `json:"code" validate:"required"`
	// Status 是改成什么状态：2 上架，3 停售，4 停用。改不回草稿。
	Status int8 `json:"status" validate:"oneof=2 3 4"`
}

// DependencyParams 是 AppUsecase.AddDependency、RemoveDependency 的参数：应用 Code 依赖应用 DependsOn。
type DependencyParams struct {
	Code      string `json:"code" validate:"required"`
	DependsOn string `json:"depends_on" validate:"required"`
}

// AppRepo 是应用和依赖的存取接口（接口定义在使用方），data 包实现它。它们是平台的数据，不分租户。
type AppRepo interface {
	// Save 保存新应用 a，返回保存后的（填上 ID），不修改 a；编码被占时返回 ErrCodeTaken。
	Save(ctx context.Context, a *App) (*App, error)
	// Update 按 a.ID 改名字、图标、简介、介绍、顺序、收费类型、状态和 UpdatedAt，返回修改后的整个应用。
	Update(ctx context.Context, a *App) (*App, error)
	// FindByCode 返回编码正好是 code 的应用，分大小写；没有时返回 ErrNotFound。
	FindByCode(ctx context.Context, code string) (*App, error)
	// List 返回全部应用，按 Sort 从小到大，一样时先建的在前。
	List(ctx context.Context) ([]*App, error)
	// Dependencies 返回全部依赖：应用 ID → 它直接依赖的应用 ID。
	Dependencies(ctx context.Context) (map[uint64][]uint64, error)
	// AddDependency 记下应用 appID 依赖应用 dependsOnID，at 是记录时间；记过了时什么都不做。
	AddDependency(ctx context.Context, appID, dependsOnID uint64, at time.Time) error
	// RemoveDependency 删掉这条依赖，本来没有时什么都不做。
	RemoveDependency(ctx context.Context, appID, dependsOnID uint64) error
}

// Option 调整 NewAppUsecase、NewSubscriptionUsecase。
type Option func(*options)

// options 是两个 usecase 共用的设置。
type options struct {
	clock func() time.Time
}

// WithClock 把取当前时间的函数换成 now，默认是 time.Now；测试用它固定时间。
func WithClock(now func() time.Time) Option {
	return func(o *options) { o.clock = now }
}

// newOptions 返回按 opts 调整过的默认设置。
func newOptions(opts []Option) options {
	o := options{clock: time.Now}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// now 返回时钟给的现在，换成 UTC、截到微秒：和表里时间列的精度一致。
func (o options) now() time.Time { return o.clock().UTC().Truncate(time.Microsecond) }

// AppUsecase 是平台管应用的业务规则：新建、改信息、上架停售停用、改依赖。参数没通过校验时返回 *mvalid.Error。
type AppUsecase struct {
	options
	repo AppRepo
}

// NewAppUsecase 创建 AppUsecase。
func NewAppUsecase(repo AppRepo, opts ...Option) *AppUsecase {
	return &AppUsecase{options: newOptions(opts), repo: repo}
}

// CreateApp 用 NewApp 造一个草稿状态的应用并保存；编码被占时返回 ErrCodeTaken。
func (uc *AppUsecase) CreateApp(ctx context.Context, p CreateAppParams) (*App, error) {
	a, err := NewApp(ctx, p, uc.now())
	if err != nil {
		return nil, err
	}
	return uc.repo.Save(ctx, a)
}

// UpdateApp 改应用 p.Code 的展示信息和收费类型，只改 p 里给了的项；改收费类型只影响以后的开通。
// 应用不存在时返回 ErrNotFound。
func (uc *AppUsecase) UpdateApp(ctx context.Context, p UpdateAppParams) (*App, error) {
	p.Name, p.Icon, p.Summary, p.Detail = trimmed(p.Name), trimmed(p.Icon), trimmed(p.Summary), trimmed(p.Detail)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	a, err := uc.repo.FindByCode(ctx, p.Code)
	if err != nil {
		return nil, err
	}
	set(&a.Name, p.Name)
	set(&a.Icon, p.Icon)
	set(&a.Summary, p.Summary)
	set(&a.Detail, p.Detail)
	set(&a.Sort, p.Sort)
	set(&a.ChargeType, p.ChargeType)
	return uc.save(ctx, a)
}

// trimmed 返回去掉首尾空白的 *s 的副本，s 是 nil 时返回 nil。不改调用方传进来的字符串。
func trimmed(s *string) *string {
	if s == nil {
		return nil
	}
	return new(strings.TrimSpace(*s))
}

// set 在 v 不是 nil 时把 *v 赋给 dst。
func set[T any](dst, v *T) {
	if v != nil {
		*dst = *v
	}
}

// save 记上修改时间，保存应用 a，返回带着依赖的结果。
func (uc *AppUsecase) save(ctx context.Context, a *App) (*App, error) {
	a.UpdatedAt = uc.now()
	a, err := uc.repo.Update(ctx, a)
	if err != nil {
		return nil, err
	}
	return uc.withDependencies(ctx, a)
}

// SetAppStatus 把应用改成上架、停售或停用，返回修改后的；本来就是这个状态时什么都不改。
//
// 草稿只能上架，停售、停用它返回 ErrDraft。上架时它直接依赖的应用都不能还是草稿，否则返回 ErrDependencyDraft。
// 应用不存在时返回 ErrNotFound。
func (uc *AppUsecase) SetAppStatus(ctx context.Context, p SetAppStatusParams) (*App, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	a, err := uc.repo.FindByCode(ctx, p.Code)
	if err != nil {
		return nil, err
	}
	if a.Status == p.Status {
		return uc.withDependencies(ctx, a)
	}
	if a.Status == StatusDraft {
		if p.Status != StatusOnSale {
			return nil, ErrDraft
		}
		if err := uc.checkDependenciesPublished(ctx, a); err != nil {
			return nil, err
		}
	}
	a.Status = p.Status
	return uc.save(ctx, a)
}

// checkDependenciesPublished 检查 a 直接依赖的应用都不是草稿。
func (uc *AppUsecase) checkDependenciesPublished(ctx context.Context, a *App) error {
	c, err := loadCatalog(ctx, uc.repo)
	if err != nil {
		return err
	}
	for _, dep := range c.dependencies(a.ID) {
		if dep.Status == StatusDraft {
			return ErrDependencyDraft
		}
	}
	return nil
}

// ListApps 返回全部应用（草稿、停用的也在内），每个都填好 DependsOn，顺序同 AppRepo.List。
func (uc *AppUsecase) ListApps(ctx context.Context) ([]*App, error) {
	c, err := loadCatalog(ctx, uc.repo)
	if err != nil {
		return nil, err
	}
	for _, a := range c.apps {
		a.DependsOn = c.dependencyCodes(a.ID)
	}
	return c.apps, nil
}

// withDependencies 给 a 填上 DependsOn。
func (uc *AppUsecase) withDependencies(ctx context.Context, a *App) (*App, error) {
	c, err := loadCatalog(ctx, uc.repo)
	if err != nil {
		return nil, err
	}
	a.DependsOn = c.dependencyCodes(a.ID)
	return a, nil
}

// AddDependency 让应用 p.Code 依赖应用 p.DependsOn，返回应用 p.Code；本来就依赖时什么都不改。
//
// 两个应用有一个不存在时返回 ErrNotFound；p.Code 不是草稿时返回 ErrNotDraft；依赖自己、或者会绕成一圈时返回
// ErrDependencyCycle。查环和写入在同一个事务里，但没有锁住整张依赖表，不要两个人同时改依赖。
func (uc *AppUsecase) AddDependency(ctx context.Context, p DependencyParams) (*App, error) {
	a, dep, err := uc.draftAndDependency(ctx, p)
	if err != nil {
		return nil, err
	}
	c, err := loadCatalog(ctx, uc.repo)
	if err != nil {
		return nil, err
	}
	if dep.ID == a.ID || c.reaches(dep.ID, a.ID) {
		return nil, ErrDependencyCycle
	}
	if err := uc.repo.AddDependency(ctx, a.ID, dep.ID, uc.now()); err != nil {
		return nil, err
	}
	return uc.withDependencies(ctx, a)
}

// RemoveDependency 去掉应用 p.Code 对 p.DependsOn 的依赖，返回应用 p.Code；本来没有时什么都不改。
// 两个应用有一个不存在时返回 ErrNotFound；p.Code 不是草稿时返回 ErrNotDraft。
func (uc *AppUsecase) RemoveDependency(ctx context.Context, p DependencyParams) (*App, error) {
	a, dep, err := uc.draftAndDependency(ctx, p)
	if err != nil {
		return nil, err
	}
	if err := uc.repo.RemoveDependency(ctx, a.ID, dep.ID); err != nil {
		return nil, err
	}
	return uc.withDependencies(ctx, a)
}

// draftAndDependency 校验 p，取两个应用：第一个要是草稿。
func (uc *AppUsecase) draftAndDependency(ctx context.Context, p DependencyParams) (a, dep *App, err error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, nil, err
	}
	if a, err = uc.repo.FindByCode(ctx, p.Code); err != nil {
		return nil, nil, err
	}
	if dep, err = uc.repo.FindByCode(ctx, p.DependsOn); err != nil {
		return nil, nil, err
	}
	if a.Status != StatusDraft {
		return nil, nil, ErrNotDraft
	}
	return a, dep, nil
}

// catalog 是一次读出来的全部应用和依赖。应用是平台的数据，数量不多，一次读完再在内存里算。
type catalog struct {
	apps []*App              // 按 AppRepo.List 的顺序
	byID map[uint64]*App     // ID → 应用
	deps map[uint64][]uint64 // 应用 ID → 它直接依赖的应用 ID
}

// loadCatalog 从 repo 读出全部应用和依赖。
func loadCatalog(ctx context.Context, repo AppRepo) (*catalog, error) {
	apps, err := repo.List(ctx)
	if err != nil {
		return nil, err
	}
	deps, err := repo.Dependencies(ctx)
	if err != nil {
		return nil, err
	}
	c := &catalog{apps: apps, byID: make(map[uint64]*App, len(apps)), deps: deps}
	for _, a := range apps {
		c.byID[a.ID] = a
	}
	return c, nil
}

// find 返回编码是 code 的应用，没有时返回 nil。
func (c *catalog) find(code string) *App {
	if i := slices.IndexFunc(c.apps, func(a *App) bool { return a.Code == code }); i >= 0 {
		return c.apps[i]
	}
	return nil
}

// dependencies 返回应用 id 直接依赖的应用，按编码排。
func (c *catalog) dependencies(id uint64) []*App {
	var deps []*App
	for _, depID := range c.deps[id] {
		if dep, ok := c.byID[depID]; ok {
			deps = append(deps, dep)
		}
	}
	slices.SortFunc(deps, func(a, b *App) int { return cmp.Compare(a.Code, b.Code) })
	return deps
}

// dependencyCodes 返回应用 id 直接依赖的应用的编码，按编码排；没有时是空切片。
func (c *catalog) dependencyCodes(id uint64) []string {
	codes := []string{}
	for _, dep := range c.dependencies(id) {
		codes = append(codes, dep.Code)
	}
	return codes
}

// reaches 报告应用 from 直接或隔几层依赖不依赖应用 to。库里万一有环也能走完。
func (c *catalog) reaches(from, to uint64) bool {
	seen := map[uint64]bool{}
	for queue := []uint64{from}; len(queue) > 0; queue = queue[1:] {
		for _, next := range c.deps[queue[0]] {
			if next == to {
				return true
			}
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return false
}
