package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// authAccounts 是鉴权用的 biz.Accounts：不管按什么 ID 找，都返回同一个账号。
type authAccounts struct {
	biz.Accounts
	account *accountbiz.Account
}

func (a authAccounts) GetAccount(context.Context, uint64) (*accountbiz.Account, error) {
	return a.account, nil
}

// authTenants 是鉴权用的 biz.Tenants：不管按什么 ID 找，都返回同一家租户。
type authTenants struct {
	biz.Tenants
	tenant *tenantsbiz.Tenant
}

func (f authTenants) GetTenant(context.Context, uint64) (*tenantsbiz.Tenant, error) {
	return f.tenant, nil
}

// TestAuthenticate 检查 token 交给了 biz，输出的每一项都是 biz 返回的；没通过的错误原样返回。每种情况的用例在 biz 的测试里。
func TestAuthenticate(t *testing.T) {
	signer, err := iauth.NewTokenSigner([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	require.NoError(t, err)
	account := &accountbiz.Account{
		ID: 1001, TenantID: 7, LoginName: "13800000000", Code: "00000001", Status: accountbiz.StatusEnabled, CredentialVersion: 1,
	}
	tenant := &tenantsbiz.Tenant{ID: 7, Code: "GS000001", Status: tenantsbiz.StatusEnabled}
	svc := NewAuthService(biz.NewAuthUsecase(authAccounts{account: account}, authTenants{tenant: tenant}, signer))
	token, _ := signer.Sign(iauth.Claims{AccountID: 1001, TenantID: 7, CredentialVersion: 1}, time.Now())

	out, err := svc.Authenticate(iscope.WithMemoryRepositories(t.Context()), token)
	require.NoError(t, err)
	assert.Equal(t, &IdentityOutput{AccountID: 1001, TenantID: 7, LoginName: "13800000000", AccountCode: "00000001"}, out)

	out, err = svc.Authenticate(iscope.WithMemoryRepositories(t.Context()), "not-a-token")
	require.ErrorIs(t, err, biz.ErrAccessTokenInvalid)
	assert.Nil(t, out)

	account.Status = accountbiz.StatusDisabled
	out, err = svc.Authenticate(iscope.WithMemoryRepositories(t.Context()), token)
	require.ErrorIs(t, err, biz.ErrAccountDisabled)
	assert.Nil(t, out)
}
