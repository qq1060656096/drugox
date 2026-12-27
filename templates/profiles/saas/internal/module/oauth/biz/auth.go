package biz

import (
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// ErrAccessTokenInvalid 表示这个 access token 不能认，要重新登录或者续期：签名不对、格式不对、过期了，
// 里面的租户或账号找不到，或者发出以后账号改过密码、停用过。具体原因只给日志看。
var ErrAccessTokenInvalid = errors.New("oauth: access token invalid")

// Identity 是鉴权认出来的人：哪家租户的哪个账号。登录名和编号是账号现在的，不是 token 里的。
type Identity struct {
	// AccountID 是账号 ID。
	AccountID uint64
	// TenantID 是账号所在的租户的 ID。
	TenantID uint64
	// LoginName 是登录名。
	LoginName string
	// AccountCode 是账号的编号，如 00000001。
	AccountCode string
}

// AuthUsecase 是鉴权的业务规则：判断一个 access token 现在还能不能用。
type AuthUsecase struct {
	signer *iauth.TokenSigner
	options
}

// NewAuthUsecase 使用发放 token 时的签名器创建鉴权用例。
func NewAuthUsecase(signer *iauth.TokenSigner, opts ...Option) *AuthUsecase {
	return &AuthUsecase{signer: signer, options: newOptions(opts)}
}

// Verify 检查签名、格式和有效期，通过后才能按凭证里的租户和账号查库。
func (uc *AuthUsecase) Verify(accessToken string) (iauth.Claims, error) {
	claims, err := uc.signer.Verify(accessToken, uc.clock().UTC())
	if err != nil {
		return iauth.Claims{}, fmt.Errorf("%w: %w", ErrAccessTokenInvalid, err)
	}
	return claims, nil
}

// Authenticate 核对租户、账号状态和凭证版本，返回账号当前的身份信息。
func (uc *AuthUsecase) Authenticate(claims iauth.Claims, tenant *tenantsbiz.Tenant, account *accountbiz.Account) (*Identity, error) {
	if claims.TenantID != tenant.ID || claims.AccountID != account.ID || account.TenantID != tenant.ID {
		return nil, ErrAccessTokenInvalid
	}
	if err := tenantUsable(tenant, uc.clock().UTC()); err != nil {
		return nil, err
	}
	if account.Status == accountbiz.StatusDisabled {
		return nil, ErrAccountDisabled
	}
	if account.CredentialVersion != claims.CredentialVersion {
		return nil, fmt.Errorf("%w: credential version is %d, now it is %d",
			ErrAccessTokenInvalid, claims.CredentialVersion, account.CredentialVersion)
	}
	return &Identity{
		AccountID:   account.ID,
		TenantID:    tenant.ID,
		LoginName:   account.LoginName,
		AccountCode: account.Code,
	}, nil
}
