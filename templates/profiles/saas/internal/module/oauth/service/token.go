package service

import (
	"context"
	"errors"
	"strconv"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/ilimit"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// tokenTypeBearer 是 TokenOutput.TokenType 的值，固定是它。
const tokenTypeBearer = "Bearer"

// IssueTokenInput 是 IssueToken 的输入，json 标签名就是表单里的字段名。校验规则在 biz.IssueTokenParams 上。
type IssueTokenInput struct {
	// GrantType 是哪一种：password 是用密码登录，refresh_token 是续期。
	GrantType string `json:"grant_type"`
	// TenantCode 是租户编号，登录时必填，不分大小写。
	TenantCode string `json:"tenant_code"`
	// Username 是登录名，登录时必填；是手机号时可以带空格、横线、+86。
	Username string `json:"username"`
	// Password 是密码，登录时必填。
	Password string `json:"password"`
	// RefreshToken 是上次拿到的 refresh token，续期时必填。
	RefreshToken string `json:"refresh_token"`
}

// RevokeInput 是 Revoke 的输入，json 标签名就是表单里的字段名。校验规则在 biz.RevokeParams 上。
type RevokeInput struct {
	// Token 是要退出的那次登录的 refresh token，必填。
	Token string `json:"token"`
}

// TokenOutput 是登录、续期成功时返回给调用方的一对 token。字段名是 OAuth 2.0 规定的（RFC 6749 第 5.1 节）。
type TokenOutput struct {
	// AccessToken 是 access token，调别的接口时放在请求头 Authorization: Bearer 后面。
	AccessToken string `json:"access_token"`
	// TokenType 固定是 Bearer。
	TokenType string `json:"token_type"`
	// ExpiresIn 是 access token 还有多少秒过期。
	ExpiresIn int `json:"expires_in"`
	// RefreshToken 是 refresh token，下次续期、退出时带上；用过一次就换新的。
	RefreshToken string `json:"refresh_token"`
}

// toTokenOutput 把 biz.TokenPair 转成 TokenOutput。
func toTokenOutput(p *biz.TokenPair) *TokenOutput {
	return &TokenOutput{
		AccessToken:  p.AccessToken,
		TokenType:    tokenTypeBearer,
		ExpiresIn:    p.ExpiresIn,
		RefreshToken: p.RefreshToken,
	}
}

// Accounts 找账号（接口定义在使用方），account 模块的 AccountUsecase 直接满足它。
// 是哪家租户从 ctx 里取；找不到返回 account 模块的 biz.ErrNotFound。
type Accounts interface {
	// FindForLogin 按登录名找内部账号。账号停没停用不判断，原样返回。
	FindForLogin(ctx context.Context, loginName string) (*accountbiz.Account, error)
	// GetAccount 按 ID 找账号；已经删了的、别家租户的都是找不到。
	GetAccount(ctx context.Context, id uint64) (*accountbiz.Account, error)
}

// Tenants 找租户（接口定义在使用方），tenants 模块的 TenantUsecase 直接满足它。
// 只管找，不判断租户能不能用；找不到返回 tenants 模块的 biz.ErrNotFound。
type Tenants interface {
	// GetTenantByCode 按租户编号找，不分大小写，首尾可以有空白。
	GetTenantByCode(ctx context.Context, code string) (*tenantsbiz.Tenant, error)
	// GetTenant 按 ID 找。
	GetTenant(ctx context.Context, id uint64) (*tenantsbiz.Tenant, error)
}

// TokenService 是登录模块的应用层，在模块的 Boot 里创建，交给 entry 包使用。
type TokenService struct {
	refreshSlots ilimit.Slots
	uc           *biz.TokenUsecase
	accounts     Accounts
	tenants      Tenants
}

// TokenOption 是创建 TokenService 时的可选项。
type TokenOption func(*TokenService)

// WithRefreshLimit 设置同时续期的请求数上限，0 不限制。密码登录和退出不占用续期的名额。
func WithRefreshLimit(n int) TokenOption {
	return func(s *TokenService) { s.refreshSlots = ilimit.New(n) }
}

// NewTokenService 创建 TokenService。
func NewTokenService(uc *biz.TokenUsecase, accounts Accounts, tenants Tenants, opts ...TokenOption) *TokenService {
	s := &TokenService{uc: uc, accounts: accounts, tenants: tenants}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// IssueToken 用密码登录，或者用 refresh token 续期，返回一对新的 token。
func (s *TokenService) IssueToken(ctx context.Context, in *IssueTokenInput) (*TokenOutput, error) {
	p := biz.IssueTokenParams(*in)
	if err := p.Validate(ctx); err != nil {
		return nil, err
	}
	var pair *biz.TokenPair
	var err error
	if p.GrantType == biz.GrantPassword {
		pair, err = s.passwordLogin(ctx, p)
	} else {
		pair, err = s.refresh(ctx, p.RefreshToken)
	}
	if err != nil {
		return nil, err
	}
	return toTokenOutput(pair), nil
}

// passwordLogin 找不到租户或账号时也交给用例验一次密码。
func (s *TokenService) passwordLogin(ctx context.Context, p biz.IssueTokenParams) (*biz.TokenPair, error) {
	release, err := iauth.AcquirePasswordRequest(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	tenant, err := s.tenants.GetTenantByCode(ctx, p.TenantCode)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return s.uc.PasswordLogin(ctx, nil, nil, p.Password)
	}
	if err != nil {
		return nil, err
	}
	account, err := s.accounts.FindForLogin(withTenant(ctx, tenant.ID), p.Username)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return s.uc.PasswordLogin(ctx, tenant, nil, p.Password)
	}
	if err != nil {
		return nil, err
	}
	return s.uc.PasswordLogin(ctx, tenant, account, p.Password)
}

// refresh 先查旧凭证、账号和租户，只有轮换凭证时才开事务。
func (s *TokenService) refresh(ctx context.Context, plain string) (*biz.TokenPair, error) {
	release, err := s.refreshSlots.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	now := s.uc.Now()
	old, err := s.uc.CheckRefreshToken(ctx, plain, now)
	if err != nil {
		return nil, err
	}
	account, err := s.accounts.GetAccount(withTenant(ctx, old.TenantID), old.AccountID)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return nil, biz.ErrAccountDisabled
	}
	if err != nil {
		return nil, err
	}
	if account.Status == accountbiz.StatusDisabled {
		return nil, biz.ErrAccountDisabled
	}
	tenant, err := s.tenants.GetTenant(ctx, old.TenantID)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, biz.ErrTenantDisabled
	}
	if err != nil {
		return nil, err
	}

	var pair *biz.TokenPair
	err = idb.Public.Transaction(ctx, func(ctx context.Context) error {
		var err error
		pair, err = s.uc.RotateToken(ctx, old, account, tenant, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return pair, nil
}

// Revoke 退出 in.Token 所在的那次登录。token 不认识、过期了、已经作废了也算成功。
func (s *TokenService) Revoke(ctx context.Context, in *RevokeInput) error {
	return s.uc.Revoke(ctx, biz.RevokeParams{Token: in.Token})
}

// withTenant 把租户 tenantID 放进 ctx：account 模块从 ctx 里取租户，登录、续期的请求不带租户，是本模块查出来的。
// ctx 里原来带着别的租户时换成这一个。
func withTenant(ctx context.Context, tenantID uint64) context.Context {
	return mtenant.WithID(ctx, strconv.FormatUint(tenantID, 10))
}
