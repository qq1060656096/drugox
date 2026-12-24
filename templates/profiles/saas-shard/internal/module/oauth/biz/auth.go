package biz

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/iauth"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants/biz"
)

// ErrAccessTokenInvalid 表示这个 access token 不能认，要重新登录或者续期：签名不对、格式不对、过期了，
// 里面的租户或账号找不到，或者发出以后账号改过密码。AuthUsecase 返回的错误包着它，后面写着是哪一种，只给日志看。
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
// 每次都查租户和账号，不缓存：停用以后，下一次请求就进不来。建好以后不再改动，可以同时给多个请求用。
type AuthUsecase struct {
	accounts Accounts
	tenants  Tenants
	signer   *iauth.TokenSigner
	clock    func() time.Time // 取当前时间，本包的测试会换掉它
}

// NewAuthUsecase 创建 AuthUsecase：账号、租户从 accounts、tenants 找，access token 用 signer 验，
// signer 的密钥要和发 token 时的一样。
func NewAuthUsecase(accounts Accounts, tenants Tenants, signer *iauth.TokenSigner) *AuthUsecase {
	return &AuthUsecase{accounts: accounts, tenants: tenants, signer: signer, clock: time.Now}
}

// Authenticate 验 accessToken，返回它是谁的。租户只认 token 里的，ctx 里原来带着别的租户也不算。按顺序判断：
//
//  1. 签名不对、格式不对、过期了：返回包着 ErrAccessTokenInvalid 的错误；
//  2. 租户找不到，或者账号找不到（包括已经删了）：返回包着 ErrAccessTokenInvalid 的错误；
//  3. 租户停用：返回 ErrTenantDisabled；租户到期：返回 ErrTenantExpired；
//  4. 账号停用：返回 ErrAccountDisabled；
//  5. 凭证版本和账号现在的不一样，也就是发出以后改过密码：返回包着 ErrAccessTokenInvalid 的错误。
//
// 不看这次登录有没有退出：退出后 access token 还能用到它过期，见 TokenUsecase.Revoke。
func (uc *AuthUsecase) Authenticate(ctx context.Context, accessToken string) (*Identity, error) {
	now := uc.clock().UTC()
	claims, err := uc.signer.Verify(accessToken, now)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrAccessTokenInvalid, err)
	}

	tenant, err := uc.tenants.GetTenant(ctx, claims.TenantID)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrAccessTokenInvalid, err)
	}
	if err != nil {
		return nil, err
	}
	account, err := uc.accounts.GetAccount(withTenant(ctx, claims.TenantID), claims.AccountID)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return nil, fmt.Errorf("%w: %w", ErrAccessTokenInvalid, err)
	}
	if err != nil {
		return nil, err
	}

	if err := tenantUsable(tenant, now); err != nil {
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
