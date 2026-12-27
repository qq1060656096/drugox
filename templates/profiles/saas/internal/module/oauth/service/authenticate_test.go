package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// 替身（fakeAccounts、fakeTenants）和测试的账号、租户、时刻在 issue_test.go。

// newSigner 用密钥 key 建一个签名器，access token 1 小时过期。
func newSigner(t *testing.T, key string) *iauth.TokenSigner {
	t.Helper()
	signer, err := iauth.NewTokenSigner([]byte(key), time.Hour)
	require.NoError(t, err)
	return signer
}

// newAuthService 用替身建一个 AuthService，时钟停在 testNow。返回的 signer 和它用的是同一个，用来签测试的 access token。
func newAuthService(t *testing.T, accounts service.Accounts, tenants service.Tenants) (*service.AuthService, *iauth.TokenSigner) {
	t.Helper()
	signer := newSigner(t, "0123456789abcdef0123456789abcdef")
	auth := biz.NewAuthUsecase(signer, biz.WithClock(func() time.Time { return testNow }))
	svc := service.NewAuthService(auth, accounts, tenants)
	return svc, signer
}

// testClaims 是 newAccount 的账号登录时 access token 里的内容。
func testClaims() iauth.Claims {
	return iauth.Claims{
		AccountID:         1001,
		LoginName:         "13800000000",
		AccountType:       accountbiz.TypeInternal,
		AccountCode:       "00000001",
		TenantID:          7,
		TenantCode:        "GS000001",
		CredentialVersion: 3,
		ChainID:           "01JFW8Q0000000000000000000",
	}
}

// TestAuthenticate 检查验过了返回账号和租户：登录名是账号现在的，不是 token 里的；
// 找账号时 ctx 里是 token 里的那家租户，原来带着别的租户也不算。差一秒过期的 token 还能用。
func TestAuthenticate(t *testing.T) {
	account := newAccount(t)
	account.LoginName = "wang@example.com" // 登录以后改过登录名
	accounts := &fakeAccounts{account: account}
	svc, signer := newAuthService(t, accounts, fakeTenants{tenant: newTenant()})

	for _, issuedAt := range []time.Time{testNow, testNow.Add(time.Second - time.Hour)} {
		token, _ := signer.Sign(testClaims(), issuedAt)
		id, err := svc.Authenticate(iscope.WithMemoryRepositories(mtenant.WithID(t.Context(), "8")), token)
		require.NoError(t, err)
		assert.Equal(t, &service.IdentityOutput{AccountID: 1001, TenantID: 7, LoginName: "wang@example.com", AccountCode: "00000001"}, id)
		assert.Equal(t, "7", accounts.tenantID, "the tenant is the one in the token")
	}
}

// TestAuthenticateInvalidToken 检查 token 本身不对：格式不对、签名不对、过期（正好到过期时间也算），
// 都返回包着 biz.ErrAccessTokenInvalid 的错误，不去找租户和账号。
func TestAuthenticateInvalidToken(t *testing.T) {
	svc, signer := newAuthService(t, nil, nil) // 去找租户、账号就会 panic
	valid, _ := signer.Sign(testClaims(), testNow)
	otherKey, _ := newSigner(t, "another-key-another-key-another-").Sign(testClaims(), testNow)
	expired, _ := signer.Sign(testClaims(), testNow.Add(-time.Hour))

	for _, tt := range []struct {
		name, token string
		cause       error
	}{
		{"empty", "", iauth.ErrTokenInvalid},
		{"not a token", "not-a-token", iauth.ErrTokenInvalid},
		{"signature cut short", valid[:len(valid)-4], iauth.ErrTokenInvalid},
		{"signed with another key", otherKey, iauth.ErrTokenInvalid},
		{"expired", expired, iauth.ErrTokenExpired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id, err := svc.Authenticate(t.Context(), tt.token)
			require.ErrorIs(t, err, biz.ErrAccessTokenInvalid)
			require.ErrorIs(t, err, tt.cause, "the cause is kept for the log")
			assert.Nil(t, id)
		})
	}
}

// TestAuthenticateRejected 检查 token 是对的、租户或账号不行：每一种返回什么错误，以及几种情况同时有时先看哪一个。
func TestAuthenticateRejected(t *testing.T) {
	disableTenant := func(tenant *tenantsbiz.Tenant) { tenant.Status = tenantsbiz.StatusDisabled }
	expireTenant := func(tenant *tenantsbiz.Tenant) { now := testNow; tenant.ExpiresAt = &now } // 正好到期也算到期
	disableAccount := func(a *accountbiz.Account) { a.Status = accountbiz.StatusDisabled }
	changePassword := func(a *accountbiz.Account) { a.CredentialVersion++ }

	for _, tt := range []struct {
		name       string
		tenant     func(*tenantsbiz.Tenant)
		tenantErr  error
		account    func(*accountbiz.Account)
		accountErr error
		want       error
	}{
		{name: "tenant not found", tenantErr: tenantsbiz.ErrNotFound, want: biz.ErrAccessTokenInvalid},
		{name: "account not found", accountErr: accountbiz.ErrNotFound, want: biz.ErrAccessTokenInvalid},
		{name: "tenant disabled", tenant: disableTenant, want: biz.ErrTenantDisabled},
		{name: "tenant expired", tenant: expireTenant, want: biz.ErrTenantExpired},
		{name: "account disabled", account: disableAccount, want: biz.ErrAccountDisabled},
		{name: "password changed", account: changePassword, want: biz.ErrAccessTokenInvalid},
		{name: "credential version went back", account: func(a *accountbiz.Account) { a.CredentialVersion-- }, want: biz.ErrAccessTokenInvalid},

		{name: "account not found before tenant disabled", tenant: disableTenant, accountErr: accountbiz.ErrNotFound, want: biz.ErrAccessTokenInvalid},
		{name: "tenant disabled before account disabled", tenant: disableTenant, account: disableAccount, want: biz.ErrTenantDisabled},
		{name: "tenant expired before password changed", tenant: expireTenant, account: changePassword, want: biz.ErrTenantExpired},
		{name: "account disabled before password changed", account: func(a *accountbiz.Account) { disableAccount(a); changePassword(a) }, want: biz.ErrAccountDisabled},
	} {
		t.Run(tt.name, func(t *testing.T) {
			tenant, account := newTenant(), newAccount(t)
			if tt.tenant != nil {
				tt.tenant(tenant)
			}
			if tt.account != nil {
				tt.account(account)
			}
			svc, signer := newAuthService(t, &fakeAccounts{account: account, err: tt.accountErr}, fakeTenants{tenant: tenant, err: tt.tenantErr})
			token, _ := signer.Sign(testClaims(), testNow)

			id, err := svc.Authenticate(iscope.WithMemoryRepositories(t.Context()), token)
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, id)
		})
	}
}

// TestAuthenticateStorageErrors 检查找租户、找账号时库出错：原样返回，不当成 token 不能认，不然库一出问题所有人都要重新登录。
func TestAuthenticateStorageErrors(t *testing.T) {
	for _, tt := range []struct {
		name     string
		accounts *fakeAccounts
		tenants  fakeTenants
	}{
		{"tenant", &fakeAccounts{account: newAccount(t)}, fakeTenants{err: errStorage}},
		{"account", &fakeAccounts{err: errStorage}, fakeTenants{tenant: newTenant()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			svc, signer := newAuthService(t, tt.accounts, tt.tenants)
			token, _ := signer.Sign(testClaims(), testNow)
			id, err := svc.Authenticate(iscope.WithMemoryRepositories(t.Context()), token)
			require.ErrorIs(t, err, errStorage)
			require.NotErrorIs(t, err, biz.ErrAccessTokenInvalid)
			assert.Nil(t, id)
		})
	}
}
