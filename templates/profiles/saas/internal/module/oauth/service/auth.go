package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/ilimit"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// IdentityOutput 是鉴权认出来的人。它只交给入口的中间件，不写进响应，所以没有 json 标签。
type IdentityOutput struct {
	// AccountID 是账号 ID。
	AccountID uint64
	// TenantID 是账号所在的租户的 ID。
	TenantID uint64
	// LoginName 是登录名。
	LoginName string
	// AccountCode 是账号的编号，如 00000001。
	AccountCode string
}

// AuthService 是鉴权的应用层，由模块的 RequireLogin 创建，交给 entry 包的中间件使用。
type AuthService struct {
	slots    ilimit.Slots
	uc       *biz.AuthUsecase
	accounts Accounts
	tenants  Tenants
}

// AuthOption 是创建 AuthService 时的可选项。
type AuthOption func(*AuthService)

// WithAuthLimit 限制同时执行鉴权的请求数。返回身份后立即释放名额，后续业务不占用。
func WithAuthLimit(n int) AuthOption {
	return func(s *AuthService) { s.slots = ilimit.New(n) }
}

// NewAuthService 创建 AuthService。
func NewAuthService(uc *biz.AuthUsecase, accounts Accounts, tenants Tenants, opts ...AuthOption) *AuthService {
	s := &AuthService{uc: uc, accounts: accounts, tenants: tenants}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// Authenticate 验 accessToken，返回它是谁的。token 不能认返回包着 biz.ErrAccessTokenInvalid 的错误，
// 租户、账号不能用返回 biz.ErrTenantDisabled、biz.ErrTenantExpired、biz.ErrAccountDisabled。
func (s *AuthService) Authenticate(ctx context.Context, accessToken string) (*IdentityOutput, error) {
	release, err := s.slots.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer release()

	// 排队结束再验证有效期。每次仍查租户和账号，停用和凭证版本变更立即生效。
	claims, err := s.uc.Verify(accessToken)
	if err != nil {
		return nil, err
	}

	tenant, err := s.tenants.GetTenant(ctx, claims.TenantID)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", biz.ErrAccessTokenInvalid, err)
	}
	if err != nil {
		return nil, err
	}
	account, err := s.accounts.GetAccount(withTenant(ctx, claims.TenantID), claims.AccountID)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", biz.ErrAccessTokenInvalid, err)
	}
	if err != nil {
		return nil, err
	}
	id, err := s.uc.Authenticate(claims, tenant, account)
	if err != nil {
		return nil, err
	}
	out := IdentityOutput(*id) // 两者字段相同，可以直接转换
	return &out, nil
}
