package service

import (
	"context"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/ilimit"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	employeesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	rolesbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
	verificationbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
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

// RegisterService 组织租户和第一个管理员的创建。
type RegisterService struct {
	dbSlots      ilimit.Slots
	tenants      *biz.RegisterUsecase
	verification *verificationbiz.CodeUsecase
	accounts     *accountbiz.AccountUsecase
	roles        *rolesbiz.RoleUsecase
	employees    *employeesbiz.EmployeeUsecase
}

// RegisterOption 是创建 RegisterService 时的可选项。
type RegisterOption func(*RegisterService)

// WithRegistrationDBLimit 让验证码核验和写入事务共享名额，不在计算密码时占用。
func WithRegistrationDBLimit(n int) RegisterOption {
	return func(s *RegisterService) { s.dbSlots = ilimit.New(n) }
}

// NewRegisterService 创建注册服务。
func NewRegisterService(tenants *biz.RegisterUsecase, verification *verificationbiz.CodeUsecase,
	accounts *accountbiz.AccountUsecase, roles *rolesbiz.RoleUsecase, employees *employeesbiz.EmployeeUsecase,
	opts ...RegisterOption,
) *RegisterService {
	s := &RegisterService{tenants: tenants, verification: verification, accounts: accounts, roles: roles, employees: employees}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// RegisterTenant 注册一家租户，返回它的编号。in 不合法、验证码不对时返回 *mvalid.Error；
// 号注册过返回 biz.ErrContactRegistered，编号被占返回 biz.ErrCodeTaken，没有业务库能分返回 biz.ErrNoDatabase。
func (s *RegisterService) RegisterTenant(ctx context.Context, in *RegisterTenantInput) (*TenantOutput, error) {
	release, err := iauth.AcquirePasswordRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	reg, err := s.tenants.PrepareRegistration(ctx, biz.RegisterTenantParams{
		Mobile: in.Mobile, Code: in.Code, TenantName: in.TenantName, Name: in.Name,
		Password: in.Password, TenantCode: in.TenantCode, TimeZone: in.TimeZone,
	})
	if err != nil {
		return nil, err
	}

	// 验证码输错次数独立提交，不能随注册失败回滚。
	codeID, err := s.checkCode(ctx, reg.Mobile, in.Code)
	if err != nil {
		return nil, biz.RegistrationError(ctx, err)
	}
	// 验证码错误时不消耗密码计算名额。计算结束才开启事务，事务中仍需原子消费验证码。
	if err := s.tenants.SetRegistrationPassword(ctx, reg, in.Password); err != nil {
		return nil, err
	}
	tenant, err := s.register(ctx, reg, codeID)
	if err != nil {
		return nil, biz.RegistrationError(ctx, err)
	}
	return &TenantOutput{TenantCode: tenant.Code}, nil
}

// checkCode 核验结束就归还名额，避免等待密码计算时阻塞其他注册事务。
func (s *RegisterService) checkCode(ctx context.Context, mobile, code string) (uint64, error) {
	release, err := s.dbSlots.Acquire(ctx)
	if err != nil {
		return 0, err
	}
	defer release()
	return s.verification.CheckCode(ctx, mobile, verificationbiz.PurposeRegister, code)
}

// register 使用已核验的验证码注册租户，所有写入共享公共库事务。
func (s *RegisterService) register(ctx context.Context, reg *biz.Registration, codeID uint64) (*biz.Tenant, error) {
	release, err := s.dbSlots.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	var tenant *biz.Tenant
	err = idb.Public.Transaction(ctx, func(ctx context.Context) error {
		// 取得连接后再确定本次注册的时间，排队期间过期的验证码不能使用。
		reg.Now = s.tenants.Now()
		if err := s.verification.ConsumeCode(ctx, codeID, reg.Now); err != nil {
			return err
		}
		var err error
		tenant, err = s.tenants.CreateTenant(ctx, reg)
		if err != nil {
			return err
		}

		account, err := s.accounts.CreateInternal(ctx, accountbiz.CreateInternalParams{
			TenantID: tenant.ID, LoginName: reg.Mobile, LoginNameType: accountbiz.LoginNameMobile,
			PasswordHash: reg.PasswordHash, VerifiedContactType: icontact.Mobile,
			VerifiedContact: reg.Mobile, Now: reg.Now,
		})
		if err != nil {
			return err
		}

		roleID, err := s.roles.CreateAdmin(ctx, tenant.ID, reg.Now)
		if err != nil {
			return err
		}
		// 其他事务还看不到这家新租户，首次分配角色无需加锁。
		if err := s.roles.SetAccountRoles(ctx, tenant.ID, account.ID, []uint64{roleID}, reg.Now); err != nil {
			return err
		}

		_, err = s.employees.CreateForAccount(ctx, employeesbiz.CreateForAccountParams{
			TenantID: tenant.ID, AccountID: account.ID, Name: reg.Name, Mobile: reg.Mobile, Now: reg.Now,
		})
		return err
	})
	if err != nil {
		return nil, s.tenants.CreateError(ctx, reg, err)
	}
	return tenant, nil
}
