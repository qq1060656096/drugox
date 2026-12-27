package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// password 是测试里那个账号的密码。
const password = "correct horse 1"

// errStorage 模拟数据库故障。
var errStorage = errors.New("storage is down")

// fakeRepo 是只能存和找的仓储：存什么都成，找的时候返回 err。
type fakeRepo struct {
	biz.RefreshTokenRepo
	err error
}

func (r fakeRepo) Save(_ context.Context, t *biz.RefreshToken) (*biz.RefreshToken, error) {
	return t, nil
}

func (r fakeRepo) FindByHash(context.Context, string) (*biz.RefreshToken, error) { return nil, r.err }

// fakeAccounts 是只有一个账号的 biz.Accounts。
type fakeAccounts struct {
	biz.Accounts
	account *accountbiz.Account
}

func (a fakeAccounts) FindForLogin(_ context.Context, loginName string) (*accountbiz.Account, error) {
	if loginName != a.account.LoginName {
		return nil, accountbiz.ErrNotFound
	}
	return a.account, nil
}

// fakeTenants 是只有一家租户 GS000001 的 biz.Tenants。
type fakeTenants struct{ biz.Tenants }

func (fakeTenants) GetTenantByCode(_ context.Context, code string) (*tenantsbiz.Tenant, error) {
	if code != "GS000001" {
		return nil, tenantsbiz.ErrNotFound
	}
	return &tenantsbiz.Tenant{ID: 7, Code: code, Status: tenantsbiz.StatusEnabled}, nil
}

// newService 用替身组装 TokenService：找 refresh token 时返回 findErr。
func newService(t *testing.T, findErr error) *TokenService {
	t.Helper()
	hash, err := iauth.HashPassword(password)
	require.NoError(t, err)
	signer, err := iauth.NewTokenSigner([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	require.NoError(t, err)
	accounts := fakeAccounts{account: &accountbiz.Account{
		ID: 1001, TenantID: 7, LoginName: "13800000000", PasswordHash: hash, Status: accountbiz.StatusEnabled,
	}}
	return NewTokenService(biz.NewTokenUsecase(fakeRepo{err: findErr}, accounts, fakeTenants{}, signer, 720*time.Hour, nil))
}

// TestIssueToken 检查输入的每一项都交给了 biz，输出是 biz 返回的那一对，token_type 是 Bearer；
// 校验失败、登录不成、续期不成的错误原样返回。校验的用例在 biz 的测试里。
func TestIssueToken(t *testing.T) {
	svc := newService(t, biz.ErrNotFound)
	in := &IssueTokenInput{GrantType: "password", TenantCode: "GS000001", Username: "13800000000", Password: password}
	out, err := svc.IssueToken(iscope.WithMemoryRepositories(t.Context()), in)
	require.NoError(t, err)
	assert.NotEmpty(t, out.AccessToken)
	assert.Equal(t, "Bearer", out.TokenType)
	assert.Equal(t, 3600, out.ExpiresIn)
	assert.NotEmpty(t, out.RefreshToken)

	out, err = svc.IssueToken(iscope.WithMemoryRepositories(t.Context()), &IssueTokenInput{GrantType: "password"})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
	assert.Nil(t, out)

	in.Password = "wrong horse 1"
	out, err = svc.IssueToken(iscope.WithMemoryRepositories(t.Context()), in)
	require.ErrorIs(t, err, biz.ErrInvalidCredentials)
	assert.Nil(t, out)

	out, err = svc.IssueToken(iscope.WithMemoryRepositories(t.Context()), &IssueTokenInput{GrantType: "refresh_token", RefreshToken: "r1"})
	require.ErrorIs(t, err, biz.ErrRefreshTokenInvalid)
	assert.Nil(t, out)
}

// TestRevoke 检查退出：token 不认识也算成功；没传 token 返回 *mvalid.Error；库出错时返回它，不当成退出成功。
func TestRevoke(t *testing.T) {
	svc := newService(t, biz.ErrNotFound)
	require.NoError(t, svc.Revoke(iscope.WithMemoryRepositories(t.Context()), &RevokeInput{Token: "r1"}))
	var ve *mvalid.Error
	require.ErrorAs(t, svc.Revoke(iscope.WithMemoryRepositories(t.Context()), &RevokeInput{}), &ve)

	require.ErrorIs(t, newService(t, errStorage).Revoke(iscope.WithMemoryRepositories(t.Context()), &RevokeInput{Token: "r1"}), errStorage)
}
