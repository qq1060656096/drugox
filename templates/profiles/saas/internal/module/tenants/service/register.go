package service

import (
	"context"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// RegisterTenantInput 是 RegisterTenant 的输入。json 标签名是 HTTP 请求体的字段名，由 biz.NewRegistration 整理和校验。
type RegisterTenantInput struct {
	// Mobile 是注册人的手机号，也是第一个账号的登录名；可以带空格、横线、+86，境外的写加号和区号。
	Mobile string `json:"mobile"`
	// Code 是发到这个手机号的验证码。
	Code string `json:"code"`
	// TenantName 是租户名，1 到 64 个字符。
	TenantName string `json:"tenant_name"`
	// Name 是注册人的姓名，最长 64 个字符；不填时用手机号。
	Name string `json:"name"`
	// Password 是第一个账号的密码，8 个字符以上、72 个字节以内。
	Password string `json:"password"`
	// TenantCode 是自己填的租户编号，1 到 32 个半角字母、数字或横线，不分大小写，不能是 GS 加数字；不填时由系统发一个。
	TenantCode string `json:"tenant_code"`
	// TimeZone 是租户的时区，写地区名，如 Asia/Shanghai；不填时用配置 tenants.default_time_zone。
	TimeZone string `json:"time_zone"`
}

// TenantOutput 是返回给调用方的租户。
type TenantOutput struct {
	// TenantCode 是租户编号，登录时要填，如 GS000001。
	TenantCode string `json:"tenant_code"`
}

// RegisterService 是注册租户的应用层，在模块的 Boot 里创建，交给 entry 包的 HTTP 接口使用。
type RegisterService struct {
	uc *biz.RegisterUsecase
}

// NewRegisterService 创建 RegisterService。
func NewRegisterService(uc *biz.RegisterUsecase) *RegisterService {
	return &RegisterService{uc: uc}
}

// RegisterTenant 注册一家租户，返回它的编号。in 不合法、验证码不对时返回 *mvalid.Error；
// 号注册过返回 biz.ErrContactRegistered，编号被占返回 biz.ErrCodeTaken，没有业务库能分返回 biz.ErrNoDatabase。
func (s *RegisterService) RegisterTenant(ctx context.Context, in *RegisterTenantInput) (*TenantOutput, error) {
	t, err := iscope.Value(ctx, iscope.Public.Use, func(ctx context.Context) (*biz.Tenant, error) {
		return s.uc.RegisterTenant(ctx, biz.RegisterTenantParams{
			Mobile:     in.Mobile,
			Code:       in.Code,
			TenantName: in.TenantName,
			Name:       in.Name,
			Password:   in.Password,
			TenantCode: in.TenantCode,
			TimeZone:   in.TimeZone,
		})
	})
	if err != nil {
		return nil, err
	}
	return &TenantOutput{TenantCode: t.Code}, nil
}

// WithRegistrationTransaction 给 RegisterRepo 的 Register 加上公共库事务。
// 校验验证码和计算密码哈希在事务外，只有消费验证码、领号和建租户一起提交。
func WithRegistrationTransaction(repo biz.RegisterRepo) biz.RegisterRepo {
	return &registrationTx{RegisterRepo: repo}
}

type registrationTx struct {
	biz.RegisterRepo
}

func (r *registrationTx) Register(ctx context.Context, reg *biz.Registration) (*biz.Tenant, error) {
	return iscope.Value(ctx, iscope.Public.Transaction, func(ctx context.Context) (*biz.Tenant, error) {
		return r.RegisterRepo.Register(ctx, reg)
	})
}
