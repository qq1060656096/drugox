package biz

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	_ "time/tzdata" // 把时区数据编进程序：运行的机器上没装时区数据，也读得出地区名
	"unicode/utf8"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
)

var (
	// ErrContactRegistered 表示这个手机号已经注册过租户：一个号只能注册一家。
	ErrContactRegistered = errors.New("tenants: contact already registered")
	// ErrCodeTaken 表示自己填的租户编号已经被别的租户占了。
	ErrCodeTaken = errors.New("tenants: tenant code already taken")
	// ErrNoDatabase 表示没有业务库能分给新租户：登记过、收新租户，而且在本进程配置里的，一个都没有。
	// 要运维用命令 tenants database add 或 open 处理，见 entry.Command。
	ErrNoDatabase = errors.New("tenants: no configured business database accepts new tenants, use the command tenants database add or open")
)

// 字段错误里的规则名（mvalid.FieldError 的 Rule），是 validate 标签写不了、本模块自己检查的几种。
// 意思和 validate 的某个标签一样的，就用那个标签的名字。
const (
	ruleMobile   = "mobile"   // mobile 不是合格的手机号
	ruleInvalid  = "invalid"  // code 不对、过期了，或者用掉了
	ruleMin      = "min"      // 太短：password 不到 8 个字符，tenant_code 填的全是空白
	ruleMax      = "max"      // 太长：password 超过 72 个字节
	ruleFormat   = "format"   // tenant_code 里有半角字母、数字、横线以外的字符
	ruleReserved = "reserved" // tenant_code 是留给系统发的样子
	ruleTimeZone = "timezone" // time_zone 不是认得的地区名
)

// maxTimeZoneChars 是时区名最多几个字符，表 tenant 的 time_zone 列就这么长。
const maxTimeZoneChars = 64

// reservedCode 匹配系统发的租户编号的样子：GS 加数字，要先用 NormalizeCode 整理。
// 前缀 GS 定在建表 sequence 的迁移里，那边改了这里跟着改。
var reservedCode = regexp.MustCompile(`^GS[0-9]+$`)

// codeChars 匹配只有半角字母、数字和横线的租户编号，空串也匹配，要先用 NormalizeCode 整理。
//
// 只看 reservedCode 不够：MySQL、SQL Server 默认的排序规则比较时不分全角半角，全角的 ＧＳ０００００１ 不匹配 reservedCode，
// 在库里却和 GS000001 相同。放它进来，系统发到这个号时就会撞上唯一键，事务回滚又把号退回去，
// 以后每次发的都是它，不自己填编号的就都注册不了。
var codeChars = regexp.MustCompile(`^[0-9A-Z-]*$`)

// RegisterTenantParams 是 RegisterUsecase.PrepareRegistration 和 NewRegistration 的参数。json 标签名是校验错误里的字段名，
// 和 HTTP 请求体的一样。没写 validate 标签的项由 NewRegistration 自己检查。
type RegisterTenantParams struct {
	// Mobile 是注册人的手机号，必填；可以带空格、横线、+86，境外的写加号和区号，由 icontact 整理和检查。
	Mobile string `json:"mobile"`
	// Code 是发到这个手机号的验证码，必填。
	Code string `json:"code" validate:"required"`
	// TenantName 是租户名，去掉首尾空白后 1 到 64 个字符。
	TenantName string `json:"tenant_name" validate:"required,max=64"`
	// Name 是注册人的姓名，去掉首尾空白后最长 64 个字符；空串表示用整理过的手机号当姓名。
	Name string `json:"name" validate:"max=64"`
	// Password 是第一个账号的密码，必填，原样使用，不去空白；长短的规则见 iauth.PasswordProblem。
	Password string `json:"password"`
	// TenantCode 是自己填的租户编号，用 NormalizeCode 整理后 1 到 32 个半角字母、数字或横线，不能是 GS 加数字；空串表示由系统发一个。
	TenantCode string `json:"tenant_code" validate:"max=32"`
	// TimeZone 是租户的时区，写地区名，如 Asia/Shanghai，见 CheckTimeZone；空串表示用默认的。
	TimeZone string `json:"time_zone"`
}

// Registration 是一次注册要写进库的内容，用 NewRegistration 造。
type Registration struct {
	// Mobile 是注册人的手机号，整理过的。它也是第一个账号的登录名。
	Mobile string
	// TenantName 是租户名。
	TenantName string
	// Name 是注册人的姓名，写进他的员工资料，不为空：没填时是 Mobile。
	Name string
	// TenantCode 是自己填的租户编号，整理过的；空串表示由 RegisterRepo 领一个。
	TenantCode string
	// PasswordHash 是密码的哈希，由 RegisterUsecase 填：算它很慢，要等别的都检查完。
	PasswordHash string
	// TimeZone 是租户的时区，地区名。
	TimeZone string
	// Now 是注册的时间（UTC），精确到微秒：租户、账号的创建时间和验证码用掉的时间都是它。
	Now time.Time
}

// NewRegistration 按 p 造一次在 now 进行的注册：整理手机号、租户名、姓名和租户编号，
// 没填姓名时用整理过的手机号，没填时区时用 defaultTimeZone。
// 内容不对时返回 *mvalid.Error，有问题的项一次都列出来，一项只列一个问题，提示语用 ctx 里的语言翻译。
//
// 它不查库，也不验验证码。返回的 Registration 还没有 PasswordHash；验证码、密码的原文不在里面。
func NewRegistration(ctx context.Context, p RegisterTenantParams, defaultTimeZone string, now time.Time) (*Registration, error) {
	filledCode := p.TenantCode != ""
	p.TenantName = strings.TrimSpace(p.TenantName)
	p.Name = strings.TrimSpace(p.Name)
	p.TenantCode = NormalizeCode(p.TenantCode)
	p.TimeZone = cmp.Or(p.TimeZone, defaultTimeZone)

	var fields []mvalid.FieldError
	if err := mvalid.Validate(ctx, p); err != nil {
		var ve *mvalid.Error
		if !errors.As(err, &ve) {
			return nil, err
		}
		fields = ve.Fields
	}
	// fail 记下 field 这一项的问题，这一项已经有问题时不再记
	fail := func(field, rule, message string) {
		if !slices.ContainsFunc(fields, func(f mvalid.FieldError) bool { return f.Field == field }) {
			fields = append(fields, mvalid.FieldError{Field: field, Rule: rule, Message: message})
		}
	}
	mobile, err := icontact.Normalize(icontact.Mobile, p.Mobile)
	if err != nil {
		fail("mobile", ruleMobile, mlang.T(ctx, "Invalid mobile number"))
	}
	switch iauth.PasswordProblem(p.Password) {
	case iauth.PasswordTooShort:
		fail("password", ruleMin, mlang.T(ctx, "Password must be at least 8 characters"))
	case iauth.PasswordTooLong:
		fail("password", ruleMax, mlang.T(ctx, "Password is too long, at most 72 bytes"))
	}
	switch {
	case filledCode && p.TenantCode == "":
		fail("tenant_code", ruleMin, mlang.T(ctx, "Tenant code cannot be blank"))
	case !codeChars.MatchString(p.TenantCode):
		fail("tenant_code", ruleFormat, mlang.T(ctx, "Tenant code can only contain half-width letters, digits and hyphens"))
	case reservedCode.MatchString(p.TenantCode):
		fail("tenant_code", ruleReserved, mlang.T(ctx, "Tenant code cannot be GS followed by digits, such codes are assigned by the system"))
	}
	if CheckTimeZone(p.TimeZone) != nil {
		fail("time_zone", ruleTimeZone, mlang.T(ctx, "Unknown time zone, use a region name such as Asia/Shanghai"))
	}
	if len(fields) > 0 {
		return nil, &mvalid.Error{Fields: fields}
	}
	return &Registration{
		Mobile:     mobile,
		TenantName: p.TenantName,
		Name:       cmp.Or(p.Name, mobile),
		TenantCode: p.TenantCode,
		TimeZone:   p.TimeZone,
		Now:        now,
	}, nil
}

// CheckTimeZone 检查 name 能不能当租户的时区：要是 time.LoadLocation 读得出来的地区名，如 Asia/Shanghai，
// 不超过 64 个字符。不收空串和 Local（不分大小写）：Local 跟着服务器的设置走，换一台机器就变了。
func CheckTimeZone(name string) error {
	if name == "" || strings.EqualFold(name, "Local") {
		return fmt.Errorf("tenants: time zone %q is not allowed, use a region name such as Asia/Shanghai", name)
	}
	if utf8.RuneCountInString(name) > maxTimeZoneChars {
		return fmt.Errorf("tenants: time zone name is longer than %d characters", maxTimeZoneChars)
	}
	if _, err := time.LoadLocation(name); err != nil {
		return fmt.Errorf("tenants: load time zone: %w", err)
	}
	return nil
}

// RegisterRepo 负责分配业务库、领取编号和保存租户。
type RegisterRepo interface {
	// CheckConflict 在注册回滚后区分手机号和租户编号冲突。
	CheckConflict(context.Context, *Registration) error
	// Create 分配业务库、领取编号并保存租户。
	Create(ctx context.Context, reg *Registration) (*Tenant, error)
}

// RegisterUsecase 负责注册资料的校验和租户的创建。
type RegisterUsecase struct {
	repo            RegisterRepo
	defaultTimeZone string
	clock           func() time.Time
}

// Option 是 NewRegisterUsecase 的可选项。
type Option func(*RegisterUsecase)

// WithClock 换掉取当前时间的时钟，测试用它固定时间；不给时用 time.Now。
func WithClock(now func() time.Time) Option {
	return func(uc *RegisterUsecase) { uc.clock = now }
}

// NewRegisterUsecase 创建注册租户的用例。
// defaultTimeZone 是没填时区时用的，要先用 CheckTimeZone 检查过。
func NewRegisterUsecase(repo RegisterRepo, defaultTimeZone string, opts ...Option) *RegisterUsecase {
	uc := &RegisterUsecase{repo: repo, defaultTimeZone: defaultTimeZone, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// now 返回时钟给的当前时间，换成 UTC、截到微秒：和表里时间列的精度一致，存进去的和之后读出来的相同。
func (uc *RegisterUsecase) now() time.Time {
	return uc.clock().UTC().Truncate(time.Microsecond)
}

// PrepareRegistration 校验并整理注册资料。验证码通过后再调用 SetRegistrationPassword。
func (uc *RegisterUsecase) PrepareRegistration(ctx context.Context, p RegisterTenantParams) (*Registration, error) {
	return NewRegistration(ctx, p, uc.defaultTimeZone, uc.now())
}

// SetRegistrationPassword 在事务外计算已校验密码的哈希。以计算结束的时间判断事务内验证码是否过期。
func (uc *RegisterUsecase) SetRegistrationPassword(ctx context.Context, reg *Registration, password string) error {
	hash, err := iauth.HashPasswordContext(ctx, password)
	if err != nil {
		return err
	}
	reg.PasswordHash, reg.Now = hash, uc.now()
	return nil
}

// CreateTenant 保存租户，分配业务库和租户编号。
func (uc *RegisterUsecase) CreateTenant(ctx context.Context, reg *Registration) (*Tenant, error) {
	return uc.repo.Create(ctx, reg)
}

// ErrTenantInsert 表示插入租户失败，需在事务结束后复查唯一键。
var ErrTenantInsert = errors.New("tenants: create tenant")

// CreateError 在回滚后区分并发注册冲突和其他错误。
func (uc *RegisterUsecase) CreateError(ctx context.Context, reg *Registration, err error) error {
	if errors.Is(err, ErrTenantInsert) {
		if conflict := uc.repo.CheckConflict(ctx, reg); conflict != nil {
			return conflict
		}
	}
	return err
}

// RegistrationError 把 verification 模块的 biz.ErrInvalidCode 转成字段是 code 的 *mvalid.Error，其他错误原样返回。
func RegistrationError(ctx context.Context, err error) error {
	if !errors.Is(err, verificationbiz.ErrInvalidCode) {
		return err
	}
	return &mvalid.Error{Fields: []mvalid.FieldError{{
		Field: "code", Rule: ruleInvalid, Message: mlang.T(ctx, "Verification code is wrong or expired"),
	}}}
}
