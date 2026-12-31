package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// authAccounts 是鉴权用的 Accounts：不管按什么 ID 找，都返回同一个账号。
type authAccounts struct {
	Accounts
	account *accountbiz.Account
}

func (a authAccounts) GetAccount(context.Context, uint64) (*accountbiz.Account, error) {
	return a.account, nil
}

// authTenants 是鉴权用的 Tenants：不管按什么 ID 找，都返回同一家租户。
type authTenants struct {
	Tenants
	tenant *tenantsbiz.Tenant
}

func (f authTenants) GetTenant(context.Context, uint64) (*tenantsbiz.Tenant, error) {
	return f.tenant, nil
}

// TestAuthenticate 检查 token 交给了 biz，输出的每一项都是 biz 返回的；没通过的错误原样返回。
func TestAuthenticate(t *testing.T) {
	signer, err := iauth.NewTokenSigner([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	require.NoError(t, err)
	account := &accountbiz.Account{
		ID: 1001, TenantID: 7, LoginName: "13800000000", Code: "00000001", Status: accountbiz.StatusEnabled, CredentialVersion: 1,
	}
	tenant := &tenantsbiz.Tenant{ID: 7, Code: "GS000001", Status: tenantsbiz.StatusEnabled}
	svc := NewAuthService(biz.NewAuthUsecase(signer), authAccounts{account: account}, authTenants{tenant: tenant}, WithAuthLimit(1))
	token, _ := signer.Sign(iauth.Claims{AccountID: 1001, TenantID: 7, CredentialVersion: 1}, time.Now())

	// 名额已满时取消的调用不能查库，也不能归还其他请求的名额。
	release, err := svc.slots.Acquire(t.Context())
	require.NoError(t, err)
	wait, cancel := context.WithCancel(t.Context())
	cancel()
	out, err := svc.Authenticate(wait, token)
	require.ErrorIs(t, err, context.Canceled)
	require.Nil(t, out)
	require.Len(t, svc.slots, 1)
	release()

	out, err = svc.Authenticate(t.Context(), token)
	require.NoError(t, err)
	assert.Equal(t, &IdentityOutput{AccountID: 1001, TenantID: 7, LoginName: "13800000000", AccountCode: "00000001"}, out)

	out, err = svc.Authenticate(t.Context(), "not-a-token")
	require.ErrorIs(t, err, biz.ErrAccessTokenInvalid)
	assert.Nil(t, out)

	account.Status = accountbiz.StatusDisabled
	out, err = svc.Authenticate(t.Context(), token)
	require.ErrorIs(t, err, biz.ErrAccountDisabled)
	assert.Nil(t, out)
}
