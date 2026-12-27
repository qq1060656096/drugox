package biz

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
)

// registeredAt 是测试里注册的时间，精确到微秒。
var registeredAt = time.Date(2026, 12, 24, 12, 0, 0, 123456000, time.UTC)

// registerParams 返回一份合格的注册内容，没填租户编号和时区。
func registerParams() RegisterTenantParams {
	return RegisterTenantParams{Mobile: "13800000000", Code: "123456", TenantName: "Acme", Password: "passw0rd"}
}

// fakeCodes 是 CodeChecker：记下收到的参数，返回 id 和 err。
type fakeCodes struct {
	id  uint64
	err error

	calls   int
	mobile  string
	purpose int8
	code    string
}

func (c *fakeCodes) CheckCode(_ context.Context, mobile string, purpose int8, code string) (uint64, error) {
	c.calls++
	c.mobile, c.purpose, c.code = mobile, purpose, code
	return c.id, c.err
}

// fakeRegisterRepo 是只记录调用的 RegisterRepo：记下收到的注册，返回编号是 GS000001 的租户或者 err。
// 实际怎么写库由 data 包的测试覆盖。
type fakeRegisterRepo struct {
	err error
	got *Registration
}

func (r *fakeRegisterRepo) Register(_ context.Context, reg *Registration) (*Tenant, error) {
	r.got = reg
	if r.err != nil {
		return nil, r.err
	}
	return &Tenant{ID: 1, Code: "GS000001", Name: reg.TenantName}, nil
}

// problems 返回 err 里的字段错误，每项写成 "字段:规则"；err 不是 *mvalid.Error 时测试失败。
func problems(t *testing.T, err error) []string {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	out := make([]string, len(ve.Fields))
	for i, f := range ve.Fields {
		assert.NotEmpty(t, f.Message, f.Field)
		out[i] = f.Field + ":" + f.Rule
	}
	return out
}

// TestNewRegistration 检查整理后的内容：手机号去掉空格和 +86，租户名、姓名去掉首尾空白，编号转成大写，
// 没填的姓名用整理过的手机号，没填的时区用默认的。
func TestNewRegistration(t *testing.T) {
	p := registerParams()
	p.Mobile, p.TenantName = "+86 138-0000-0000", "  Acme 商店\t"
	reg, err := NewRegistration(t.Context(), p, "Asia/Shanghai", registeredAt)
	require.NoError(t, err)
	assert.Equal(t, &Registration{
		Mobile: "13800000000", TenantName: "Acme 商店", Name: "13800000000", TimeZone: "Asia/Shanghai", Now: registeredAt,
	}, reg, "the code id and the password hash are filled in later")

	p.TenantCode, p.TimeZone = " acme-1 ", "America/New_York"
	reg, err = NewRegistration(t.Context(), p, "Asia/Shanghai", registeredAt)
	require.NoError(t, err)
	assert.Equal(t, "ACME-1", reg.TenantCode)
	assert.Equal(t, "America/New_York", reg.TimeZone)

	for name, want := range map[string]string{"  王伟\t": "王伟", " \t　": "13800000000"} {
		p.Name = name
		reg, err = NewRegistration(t.Context(), p, "Asia/Shanghai", registeredAt)
		require.NoError(t, err)
		assert.Equal(t, want, reg.Name, "%q", name)
	}
}

// TestNewRegistrationInvalid 检查每条规则和它的边界：want 为空表示合格，否则是有问题的字段和规则，一项只列一个问题。
func TestNewRegistrationInvalid(t *testing.T) {
	for _, tt := range []struct {
		name string
		edit func(p *RegisterTenantParams)
		want []string
	}{
		{"mobile missing", func(p *RegisterTenantParams) { p.Mobile = "" }, []string{"mobile:mobile"}},
		{"mobile too short", func(p *RegisterTenantParams) { p.Mobile = "1380000" }, []string{"mobile:mobile"}},
		{"code missing", func(p *RegisterTenantParams) { p.Code = "" }, []string{"code:required"}},
		{"tenant name blank", func(p *RegisterTenantParams) { p.TenantName = " \t" }, []string{"tenant_name:required"}},
		{"tenant name 64 characters", func(p *RegisterTenantParams) { p.TenantName = strings.Repeat("店", 64) }, nil},
		{"tenant name 65 characters", func(p *RegisterTenantParams) { p.TenantName = strings.Repeat("店", 65) }, []string{"tenant_name:max"}},
		{"name 64 characters", func(p *RegisterTenantParams) { p.Name = strings.Repeat("王", 64) }, nil},
		{"name 65 characters", func(p *RegisterTenantParams) { p.Name = strings.Repeat("王", 65) }, []string{"name:max"}},
		{"name 64 characters and spaces around", func(p *RegisterTenantParams) { p.Name = " " + strings.Repeat("王", 64) + " " }, nil},
		{"password missing", func(p *RegisterTenantParams) { p.Password = "" }, []string{"password:min"}},
		{"password 7 characters", func(p *RegisterTenantParams) { p.Password = "1234567" }, []string{"password:min"}},
		{"password 72 bytes", func(p *RegisterTenantParams) { p.Password = strings.Repeat("a", 72) }, nil},
		{"password 73 bytes", func(p *RegisterTenantParams) { p.Password = strings.Repeat("a", 73) }, []string{"password:max"}},
		{"tenant code blank", func(p *RegisterTenantParams) { p.TenantCode = "  " }, []string{"tenant_code:min"}},
		{"tenant code 32 characters", func(p *RegisterTenantParams) { p.TenantCode = strings.Repeat("a", 32) }, nil},
		{"tenant code 33 characters", func(p *RegisterTenantParams) { p.TenantCode = strings.Repeat("a", 33) }, []string{"tenant_code:max"}},
		{"tenant code like a system one", func(p *RegisterTenantParams) { p.TenantCode = "gs000009" }, []string{"tenant_code:reserved"}},
		{"tenant code like a short system one", func(p *RegisterTenantParams) { p.TenantCode = " Gs1 " }, []string{"tenant_code:reserved"}},
		{"tenant code only starts with GS", func(p *RegisterTenantParams) { p.TenantCode = "GS" }, nil},
		{"tenant code GS and more than digits", func(p *RegisterTenantParams) { p.TenantCode = "GS1A" }, nil},
		{"tenant code letters, digits and hyphens", func(p *RegisterTenantParams) { p.TenantCode = "-Az09-" }, nil},
		// 全角的 GS 加数字：MySQL、SQL Server 比较时当成半角的，放进来就占了系统还没发的号
		{"tenant code full-width like a system one", func(p *RegisterTenantParams) { p.TenantCode = "ＧＳ００００６５" }, []string{"tenant_code:format"}},
		{"tenant code full-width digit", func(p *RegisterTenantParams) { p.TenantCode = "GS00006５" }, []string{"tenant_code:format"}},
		{"tenant code letter with an accent", func(p *RegisterTenantParams) { p.TenantCode = "acmé" }, []string{"tenant_code:format"}},
		{"tenant code Chinese", func(p *RegisterTenantParams) { p.TenantCode = "商店" }, []string{"tenant_code:format"}},
		{"tenant code space inside", func(p *RegisterTenantParams) { p.TenantCode = "GS 000065" }, []string{"tenant_code:format"}},
		{"tenant code invisible character", func(p *RegisterTenantParams) { p.TenantCode = "GS\u200b000065" }, []string{"tenant_code:format"}},
		{"tenant code underscore", func(p *RegisterTenantParams) { p.TenantCode = "acme_1" }, []string{"tenant_code:format"}},
		// ſ 转成大写是半角的 S，整理后就是系统发的样子
		{"tenant code turns into a system one", func(p *RegisterTenantParams) { p.TenantCode = "gſ000065" }, []string{"tenant_code:reserved"}},
		{"time zone Local", func(p *RegisterTenantParams) { p.TimeZone = "Local" }, []string{"time_zone:timezone"}},
		{"time zone unknown", func(p *RegisterTenantParams) { p.TimeZone = "Asia/Nowhere" }, []string{"time_zone:timezone"}},
		{"time zone offset", func(p *RegisterTenantParams) { p.TimeZone = "+08:00" }, []string{"time_zone:timezone"}},
		{"everything wrong", func(p *RegisterTenantParams) {
			*p = RegisterTenantParams{TenantCode: "GS000001", TimeZone: "Local"}
		}, []string{"code:required", "tenant_name:required", "mobile:mobile", "password:min", "tenant_code:reserved", "time_zone:timezone"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := registerParams()
			tt.edit(&p)
			reg, err := NewRegistration(t.Context(), p, "Asia/Shanghai", registeredAt)
			if tt.want == nil {
				require.NoError(t, err)
				return
			}
			assert.Nil(t, reg)
			assert.ElementsMatch(t, tt.want, problems(t, err))
		})
	}
}

// TestCheckTimeZone 检查只收读得出来的地区名。
func TestCheckTimeZone(t *testing.T) {
	for _, name := range []string{"Asia/Shanghai", "America/Argentina/Buenos_Aires", "UTC"} {
		assert.NoError(t, CheckTimeZone(name), name)
	}
	for _, name := range []string{"", "Local", "local", "Asia/Nowhere", "../etc/passwd", "UTC+8", strings.Repeat("a", 65)} {
		assert.Error(t, CheckTimeZone(name), name)
	}
}

// TestRegisterTenant 检查用整理过的手机号、注册的用途验验证码，交给仓储的内容带着验证码的 ID、密码的哈希和截到微秒的 UTC 时间。
func TestRegisterTenant(t *testing.T) {
	codes, repo := &fakeCodes{id: 7}, &fakeRegisterRepo{}
	local := registeredAt.Add(789).In(time.FixedZone("UTC+8", 8*60*60)) // 多 789 纳秒，时区也不是 UTC
	uc := NewRegisterUsecase(repo, codes, "Asia/Shanghai", WithClock(func() time.Time { return local }))
	p := registerParams()
	p.Mobile = "+86 138 0000 0000"
	tenant, err := registerTenant(t.Context(), uc, p)
	require.NoError(t, err)
	assert.Equal(t, "GS000001", tenant.Code)

	assert.Equal(t, 1, codes.calls)
	assert.Equal(t, "13800000000", codes.mobile)
	assert.Equal(t, verificationbiz.PurposeRegister, codes.purpose)
	assert.Equal(t, "123456", codes.code)

	require.NotNil(t, repo.got)
	assert.True(t, iauth.CheckPassword(repo.got.PasswordHash, "passw0rd"), "the hash is of the password as given")
	assert.Equal(t, &Registration{
		Mobile: "13800000000", CodeID: 7, TenantName: "Acme", Name: "13800000000", PasswordHash: repo.got.PasswordHash,
		TimeZone: "Asia/Shanghai", Now: registeredAt,
	}, repo.got)
}

// TestRegisterTenantErrors 检查哪一步出错就停在哪一步：内容不对时不验验证码，验证码不对时不写库；
// 验证码不对、写库时才发现刚被用掉，都是字段 code 的错误；其他错误原样返回。
func TestRegisterTenantErrors(t *testing.T) {
	errStorage := errors.New("storage unavailable")
	t.Run("invalid content", func(t *testing.T) {
		codes, repo := &fakeCodes{id: 7}, &fakeRegisterRepo{}
		_, err := NewRegisterUsecase(repo, codes, "Asia/Shanghai").PrepareRegistration(t.Context(), RegisterTenantParams{})
		assert.ElementsMatch(t, []string{"mobile:mobile", "code:required", "tenant_name:required", "password:min"}, problems(t, err))
		assert.Zero(t, codes.calls)
		assert.Nil(t, repo.got)
	})
	for _, tt := range []struct {
		name     string
		codesErr error
		repoErr  error
		want     error // nil 表示要字段 code 的错误
	}{
		{"wrong code", verificationbiz.ErrInvalidCode, nil, nil},
		{"code used in the meantime", nil, verificationbiz.ErrInvalidCode, nil},
		{"checking the code fails", errStorage, nil, errStorage},
		{"contact registered", nil, ErrContactRegistered, ErrContactRegistered},
		{"tenant code taken", nil, ErrCodeTaken, ErrCodeTaken},
		{"no database", nil, ErrNoDatabase, ErrNoDatabase},
		{"saving fails", nil, errStorage, errStorage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRegisterRepo{err: tt.repoErr}
			uc := NewRegisterUsecase(repo, &fakeCodes{id: 7, err: tt.codesErr}, "Asia/Shanghai")
			tenant, err := registerTenant(t.Context(), uc, registerParams())
			assert.Nil(t, tenant)
			if tt.want == nil {
				assert.Equal(t, []string{"code:invalid"}, problems(t, err))
			} else {
				assert.Equal(t, tt.want, err)
			}
			assert.Equal(t, tt.codesErr != nil, repo.got == nil, "nothing is saved unless the code is right")
		})
	}
}

// registerTenant 用内存仓储检查注册前的校验和注册写入。
func registerTenant(ctx context.Context, uc *RegisterUsecase, p RegisterTenantParams) (*Tenant, error) {
	reg, err := uc.PrepareRegistration(ctx, p)
	if err != nil {
		return nil, err
	}
	return uc.RegisterTenant(ctx, reg)
}
