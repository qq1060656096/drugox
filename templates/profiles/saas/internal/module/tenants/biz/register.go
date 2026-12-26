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

// RegisterTenantParams 是 RegisterUsecase.RegisterTenant 和 NewRegistration 的参数。json 标签名是校验错误里的字段名，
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
	// CodeID 是验过的那条验证码的 ID，验过后由 RegisterUsecase 填。
	CodeID uint64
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
// 它不查库，也不验验证码。返回的 Registration 还没有 CodeID 和 PasswordHash；验证码、密码的原文不在里面。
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

// CodeChecker 验验证码（接口定义在使用方），verification 模块的 CodeUsecase 直接满足它。
type CodeChecker interface {
	// CheckCode 验 code 是不是手机号 mobile、用途 purpose 最新的一条验证码，对了返回这一条的 ID，这时还没标成用掉；
	// 不对返回 verification 模块的 biz.ErrInvalidCode。它自己提交，不能在注册的事务里调。
	CheckCode(ctx context.Context, mobile string, purpose int8, code string) (id uint64, err error)
}

// RegisterRepo 是 RegisterUsecase 需要的存取接口（接口定义在使用方），data 包实现它。
type RegisterRepo interface {
	// Register 在一个事务里用掉验证码 reg.CodeID、挑一个业务库、建租户、建第一个账号，再给租户建系统角色
	// （管理员）分给这个账号、建这个账号的员工资料（姓名 reg.Name，手机号 reg.Mobile），返回建好的租户。
	// 失败时什么都不留下，验证码还能再用：
	//
	//   - 验证码刚被别的请求用掉，返回 verification 模块的 biz.ErrInvalidCode；
	//   - 没有业务库能分，返回 ErrNoDatabase；
	//   - 这个号注册过，返回 ErrContactRegistered；自己填的编号被占，返回 ErrCodeTaken。
	Register(ctx context.Context, reg *Registration) (*Tenant, error)
}

// RegisterUsecase 是注册租户的业务规则：手机号要收过验证码，一个号只能注册一家；注册好就有业务库和第一个账号，
// 这个账号是管理员，有一行员工资料。
type RegisterUsecase struct {
	repo            RegisterRepo
	codes           CodeChecker
	defaultTimeZone string
	clock           func() time.Time
}

// Option 是 NewRegisterUsecase 的可选项。
type Option func(*RegisterUsecase)

// WithClock 换掉取当前时间的时钟，测试用它固定时间；不给时用 time.Now。
func WithClock(now func() time.Time) Option {
	return func(uc *RegisterUsecase) { uc.clock = now }
}

// NewRegisterUsecase 创建 RegisterUsecase：验证码用 codes 验，注册的内容由 repo 写进库。
// defaultTimeZone 是没填时区时用的，要先用 CheckTimeZone 检查过。
func NewRegisterUsecase(repo RegisterRepo, codes CodeChecker, defaultTimeZone string, opts ...Option) *RegisterUsecase {
	uc := &RegisterUsecase{repo: repo, codes: codes, defaultTimeZone: defaultTimeZone, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// now 返回时钟给的当前时间，换成 UTC、截到微秒：和表里时间列的精度一致，存进去的和之后读出来的相同。
func (uc *RegisterUsecase) now() time.Time {
	return uc.clock().UTC().Truncate(time.Microsecond)
}

// RegisterTenant 注册一家租户，返回建好的租户，按顺序做：
//
//  1. 用 NewRegistration 整理、校验 p；
//  2. 算密码的哈希。它很慢，放在事务外面：注册的事务占着发号的那一行，别人都在等；
//  3. 验验证码，输错的那一次由 verification 模块记下；
//  4. 交给 RegisterRepo 在一个事务里写进库。
//
// 内容不对、验证码不对都返回 *mvalid.Error，验证码的字段是 code，不说是不对、过期了还是用掉了。
// 其他错误见 RegisterRepo.Register：ErrNoDatabase、ErrContactRegistered、ErrCodeTaken。
func (uc *RegisterUsecase) RegisterTenant(ctx context.Context, p RegisterTenantParams) (*Tenant, error) {
	reg, err := NewRegistration(ctx, p, uc.defaultTimeZone, uc.now())
	if err != nil {
		return nil, err
	}
	if reg.PasswordHash, err = iauth.HashPassword(p.Password); err != nil {
		return nil, err
	}
	if reg.CodeID, err = uc.codes.CheckCode(ctx, reg.Mobile, verificationbiz.PurposeRegister, p.Code); err != nil {
		return nil, codeError(ctx, err)
	}
	t, err := uc.repo.Register(ctx, reg)
	if err != nil {
		return nil, codeError(ctx, err)
	}
	return t, nil
}

// codeError 把 verification 模块的 biz.ErrInvalidCode 转成字段是 code 的 *mvalid.Error，其他错误原样返回。
func codeError(ctx context.Context, err error) error {
	if !errors.Is(err, verificationbiz.ErrInvalidCode) {
		return err
	}
	return &mvalid.Error{Fields: []mvalid.FieldError{{
		Field: "code", Rule: ruleInvalid, Message: mlang.T(ctx, "Verification code is wrong or expired"),
	}}}
}
