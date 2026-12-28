package service_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"

	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// 这里用放在内存里的替身测业务规则，不连库；走完整请求、连库的测试在 entry 包。

// testNow 是测试的时钟停着的时刻。
var testNow = time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)

const (
	// testRefreshTTL 是测试里 refresh token 的有效期。
	testRefreshTTL = 720 * time.Hour
	// testPassword 是测试里那个账号的密码。
	testPassword = "correct horse 1"
	// testPlain 是测试里已经发出去的那张 refresh token 的原文。
	testPlain = "refresh-token-r1"
)

// errStorage 模拟数据库故障。
var errStorage = errors.New("storage is down")

// testPasswordHash 返回 testPassword 的哈希；bcrypt 慢，整个测试进程只算一次。
var testPasswordHash = sync.OnceValues(func() (string, error) {
	return iauth.HashPassword(testPassword)
})

// fakeRepo 是内存里的 biz.RefreshTokenRepo：找的时候按哈希从 tokens 里取，别的方法只把收到的东西记下来。
type fakeRepo struct {
	tokens    map[string]*biz.RefreshToken // 键是哈希
	findErr   error                        // 不是 nil 时 FindByHash 返回它
	rotateErr error                        // Rotate 返回它
	saveErr   error                        // Save 返回它
	revokeErr error                        // RevokeChain 返回它
	saved     []*biz.RefreshToken          // Save 收到的
	rotated   []uint64                     // Rotate 收到的 oldID
	grace     time.Duration                // Rotate 最近一次收到的 grace
	revoked   []string                     // RevokeChain 收到的链的编号
}

func (r *fakeRepo) Save(_ context.Context, t *biz.RefreshToken) (*biz.RefreshToken, error) {
	r.saved = append(r.saved, t)
	return t, r.saveErr
}

func (r *fakeRepo) FindByHash(_ context.Context, hash string) (*biz.RefreshToken, error) {
	if r.findErr != nil {
		return nil, r.findErr
	}
	t, ok := r.tokens[hash]
	if !ok {
		return nil, biz.ErrNotFound
	}
	return t, nil
}

func (r *fakeRepo) Rotate(_ context.Context, oldID uint64, _ time.Time, grace time.Duration, next *biz.RefreshToken) (*biz.RefreshToken, error) {
	r.rotated = append(r.rotated, oldID)
	r.grace = grace
	return next, r.rotateErr
}

func (r *fakeRepo) RevokeChain(_ context.Context, chainID string, _ time.Time) error {
	r.revoked = append(r.revoked, chainID)
	return r.revokeErr
}

// fakeAccounts 是假的 service.Accounts：不管找谁都返回同一个账号、同一个错误，记下最近一次 ctx 里的租户和登录名。
type fakeAccounts struct {
	account   *accountbiz.Account
	err       error
	tenantID  string
	loginName string
}

func (a *fakeAccounts) FindForLogin(ctx context.Context, loginName string) (*accountbiz.Account, error) {
	a.tenantID, _ = mtenant.ID(ctx)
	a.loginName = loginName
	return a.account, a.err
}

func (a *fakeAccounts) GetAccount(ctx context.Context, _ uint64) (*accountbiz.Account, error) {
	a.tenantID, _ = mtenant.ID(ctx)
	return a.account, a.err
}

// fakeTenants 是假的 service.Tenants：不管找谁都返回同一家租户、同一个错误。
type fakeTenants struct {
	tenant *tenantsbiz.Tenant
	err    error
}

func (f fakeTenants) GetTenantByCode(context.Context, string) (*tenantsbiz.Tenant, error) {
	return f.tenant, f.err
}

func (f fakeTenants) GetTenant(context.Context, uint64) (*tenantsbiz.Tenant, error) {
	return f.tenant, f.err
}

// newTokenService 用内存仓储和固定时钟组装登录服务。
func newTokenService(t *testing.T, repo biz.RefreshTokenRepo, accounts service.Accounts, tenants service.Tenants, logs ...*slog.Logger) (*service.TokenService, *iauth.TokenSigner) {
	t.Helper()
	signer, err := iauth.NewTokenSigner([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	require.NoError(t, err)
	log := slog.New(slog.DiscardHandler)
	if len(logs) > 0 {
		log = logs[0]
	}
	uc := biz.NewTokenUsecase(repo, signer, testRefreshTTL, log, biz.WithClock(func() time.Time { return testNow }))
	return service.NewTokenService(uc, accounts, tenants), signer
}

// newAccount 返回租户 7 的一个内部账号：启用，密码是 testPassword。
func newAccount(t *testing.T) *accountbiz.Account {
	t.Helper()
	hash, err := testPasswordHash()
	require.NoError(t, err)
	return &accountbiz.Account{
		ID:                1001,
		TenantID:          7,
		Type:              accountbiz.TypeInternal,
		LoginName:         "13800000000",
		LoginNameType:     accountbiz.LoginNameMobile,
		Code:              "00000001",
		PasswordHash:      hash,
		Status:            accountbiz.StatusEnabled,
		CredentialVersion: 3,
	}
}

// newTenant 返回租户 7：启用，不到期。
func newTenant() *tenantsbiz.Tenant {
	return &tenantsbiz.Tenant{ID: 7, Code: "GS000001", Name: "Shop", Status: tenantsbiz.StatusEnabled}
}

// issued 返回已经发给 newAccount 的一张 refresh token：没用过、没作废，一小时后过期。它的原文是 testPlain。
func issued() *biz.RefreshToken {
	return &biz.RefreshToken{
		ID:        5,
		TokenHash: iauth.HashRefreshToken(testPlain),
		TenantID:  7,
		AccountID: 1001,
		ChainID:   ulid.Make().String(),
		ExpiresAt: testNow.Add(time.Hour),
		CreatedAt: testNow.Add(-time.Hour),
	}
}

// stored 返回只有 token 这一张的 tokens。
func stored(token *biz.RefreshToken) map[string]*biz.RefreshToken {
	return map[string]*biz.RefreshToken{token.TokenHash: token}
}

// login 返回用密码 password 登录的参数。
func login(password string) biz.IssueTokenParams {
	return biz.IssueTokenParams{GrantType: biz.GrantPassword, TenantCode: "GS000001", Username: "13800000000", Password: password}
}

// refreshParams 是拿 testPlain 续期的参数。
var refreshParams = biz.IssueTokenParams{GrantType: biz.GrantRefreshToken, RefreshToken: testPlain}

// TestPasswordLogin 检查登录成功：access token 里是账号和租户的内容；要存的那一条只有 refresh token 的哈希，
// 链的编号是 ULID，和 access token 里的是同一个，现在发出、过 testRefreshTTL 过期。
func TestPasswordLogin(t *testing.T) {
	repo := &fakeRepo{}
	svc, signer := newTokenService(t, repo, &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()})

	pair, err := issueToken(t, svc, t.Context(), login(testPassword))
	require.NoError(t, err)
	assert.Equal(t, 3600, pair.ExpiresIn)

	claims, err := signer.Verify(pair.AccessToken, testNow)
	require.NoError(t, err)
	_, err = ulid.ParseStrict(claims.ChainID)
	require.NoError(t, err, "the chain id is a ULID")
	assert.Equal(t, iauth.Claims{
		AccountID:         1001,
		LoginName:         "13800000000",
		AccountType:       accountbiz.TypeInternal,
		AccountCode:       "00000001",
		TenantID:          7,
		TenantCode:        "GS000001",
		CredentialVersion: 3,
		ChainID:           claims.ChainID,
		IssuedAt:          testNow,
		ExpiresAt:         testNow.Add(time.Hour),
	}, claims)

	assert.Equal(t, []*biz.RefreshToken{{
		TokenHash: iauth.HashRefreshToken(pair.RefreshToken),
		TenantID:  7,
		AccountID: 1001,
		ChainID:   claims.ChainID,
		ExpiresAt: testNow.Add(testRefreshTTL),
		CreatedAt: testNow,
	}}, repo.saved)
	assert.NotEqual(t, pair.RefreshToken, repo.saved[0].TokenHash, "only the hash is stored")
}

// TestPasswordLoginUsername 检查登录名是手机号时整理过再找，不是手机号的只去掉首尾空白；
// 找账号时 ctx 里是查出来的那家租户，原来带着别的租户也不算。
func TestPasswordLoginUsername(t *testing.T) {
	for _, tt := range []struct{ name, username, want string }{
		{"mobile", "13800000000", "13800000000"},
		{"mobile with spaces", " 138 0000 0000 ", "13800000000"},
		{"mobile with +86", "+86 138-0000-0000", "13800000000"},
		{"overseas mobile", "+44 7911 123456", "+447911123456"},
		{"email", " wang@example.com\t", "wang@example.com"},
		{"custom name", " wang lei ", "wang lei"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			accounts := &fakeAccounts{account: newAccount(t)}
			svc, _ := newTokenService(t, &fakeRepo{}, accounts, fakeTenants{tenant: newTenant()})
			p := login(testPassword)
			p.Username = tt.username
			_, err := issueToken(t, svc, mtenant.WithID(t.Context(), "8"), p)
			require.NoError(t, err)
			assert.Equal(t, tt.want, accounts.loginName)
			assert.Equal(t, "7", accounts.tenantID)
		})
	}
}

// TestIssueTokenInvalid 检查少了必填的项时返回 *mvalid.Error，有问题的项都列出来，字段名是表单里的；
// 只有空白的租户编号、登录名也算没填；grant_type 不认识返回 biz.ErrUnsupportedGrantType。都不去找账号和 token。
func TestIssueTokenInvalid(t *testing.T) {
	for _, tt := range []struct {
		name   string
		params biz.IssueTokenParams
		want   []string // 有问题的字段，空的表示返回 biz.ErrUnsupportedGrantType
	}{
		{"nothing at all", biz.IssueTokenParams{}, []string{"grant_type"}},
		{
			"no grant type",
			biz.IssueTokenParams{TenantCode: "GS000001", Username: "13800000000", Password: testPassword, RefreshToken: testPlain},
			[]string{"grant_type"},
		},
		{
			"password: no tenant code",
			biz.IssueTokenParams{GrantType: "password", Username: "13800000000", Password: testPassword},
			[]string{"tenant_code"},
		},
		{
			"password: no username",
			biz.IssueTokenParams{GrantType: "password", TenantCode: "GS000001", Password: testPassword},
			[]string{"username"},
		},
		{
			"password: no password",
			biz.IssueTokenParams{GrantType: "password", TenantCode: "GS000001", Username: "13800000000"},
			[]string{"password"},
		},
		{
			"password: blank tenant code",
			biz.IssueTokenParams{GrantType: "password", TenantCode: "  ", Username: "13800000000", Password: testPassword},
			[]string{"tenant_code"},
		},
		{
			"password: blank username",
			biz.IssueTokenParams{GrantType: "password", TenantCode: "GS000001", Username: " \t", Password: testPassword},
			[]string{"username"},
		},
		{
			"password: only a refresh token",
			biz.IssueTokenParams{GrantType: "password", RefreshToken: testPlain},
			[]string{"tenant_code", "username", "password"},
		},
		{"refresh: no refresh token", biz.IssueTokenParams{GrantType: "refresh_token"}, []string{"refresh_token"}},
		{
			"refresh: only the password fields",
			biz.IssueTokenParams{GrantType: "refresh_token", TenantCode: "GS000001", Username: "13800000000", Password: testPassword},
			[]string{"refresh_token"},
		},
		{
			"unknown grant type",
			biz.IssueTokenParams{GrantType: "client_credentials", TenantCode: "GS000001", Username: "13800000000", Password: testPassword},
			nil,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// 仓储、账号、租户都是 nil：用到了就会 panic
			svc, _ := newTokenService(t, nil, nil, nil)
			pair, err := issueToken(t, svc, t.Context(), tt.params)
			assert.Nil(t, pair)
			if tt.want == nil {
				require.ErrorIs(t, err, biz.ErrUnsupportedGrantType)
				return
			}
			assert.Equal(t, tt.want, invalidFields(t, err))
		})
	}
}

// invalidFields 要求 err 是 *mvalid.Error，返回有问题的字段名。
func invalidFields(t *testing.T, err error) []string {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	fields := make([]string, len(ve.Fields))
	for i, f := range ve.Fields {
		fields[i] = f.Field
	}
	return fields
}

// TestPasswordLoginDummyPassword 检查假哈希只用来耗时间，不会让人登录进去：租户找不到、账号找不到、账号没有密码时，
// 就算填的密码正好是算假哈希用的那个，也是 biz.ErrInvalidCredentials。
func TestPasswordLoginDummyPassword(t *testing.T) {
	noPassword := newAccount(t)
	noPassword.PasswordHash = ""
	for _, tt := range []struct {
		name     string
		accounts *fakeAccounts
		tenants  fakeTenants
	}{
		{"no such tenant", &fakeAccounts{account: newAccount(t)}, fakeTenants{err: tenantsbiz.ErrNotFound}},
		{"no such account", &fakeAccounts{err: accountbiz.ErrNotFound}, fakeTenants{tenant: newTenant()}},
		{"account without a password", &fakeAccounts{account: noPassword}, fakeTenants{tenant: newTenant()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := &fakeRepo{}
			svc, _ := newTokenService(t, repo, tt.accounts, tt.tenants)
			for _, password := range []string{"drugox dummy password", testPassword} {
				pair, err := issueToken(t, svc, t.Context(), login(password))
				require.ErrorIs(t, err, biz.ErrInvalidCredentials)
				assert.Nil(t, pair)
			}
			assert.Empty(t, repo.saved, "nothing is issued")
		})
	}
}

// TestRefreshStale 检查续期的最后一步发现换不了（Rotate 返回 biz.ErrStale，如正好在退出）：返回 biz.ErrRefreshTokenInvalid，不作废这条链。
func TestRefreshStale(t *testing.T) {
	repo := &fakeRepo{tokens: stored(issued()), rotateErr: biz.ErrStale}
	accounts := &fakeAccounts{account: newAccount(t)}
	svc, _ := newTokenService(t, repo, accounts, fakeTenants{tenant: newTenant()})

	pair, err := issueToken(t, svc, t.Context(), refreshParams)
	require.ErrorIs(t, err, biz.ErrRefreshTokenInvalid)
	assert.Nil(t, pair)
	assert.Equal(t, []uint64{5}, repo.rotated, "it did try to rotate")
	assert.Empty(t, repo.revoked, "losing the race does not revoke the chain")
	assert.Equal(t, "7", accounts.tenantID, "the account is looked up in the tenant of the refresh token")
}

// TestRefreshReuseGrace 检查用过的又拿来续期：还不到 biz.ReuseGrace 时照常发一对新的，在同一条链上，不作废、不记日志；
// 正好到 biz.ReuseGrace 就当成被偷了。用掉的时间比现在还晚（几台机器的时钟差一点）也算没到。
func TestRefreshReuseGrace(t *testing.T) {
	for _, tt := range []struct {
		name   string
		usedAt time.Time
		ok     bool
	}{
		{"just used", testNow, true},
		{"used by a server whose clock is ahead", testNow.Add(time.Second), true},
		{"right before the grace ends", testNow.Add(-biz.ReuseGrace + time.Microsecond), true},
		{"when the grace ends", testNow.Add(-biz.ReuseGrace), false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			token.UsedAt = &tt.usedAt
			repo := &fakeRepo{tokens: stored(token)}
			var log bytes.Buffer
			svc, signer := newTokenService(t, repo, &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()}, slog.New(slog.NewJSONHandler(&log, nil)))

			pair, err := issueToken(t, svc, t.Context(), refreshParams)
			if !tt.ok {
				require.ErrorIs(t, err, biz.ErrRefreshTokenInvalid)
				assert.Nil(t, pair)
				assert.Empty(t, repo.rotated)
				assert.Equal(t, []string{token.ChainID}, repo.revoked)
				return
			}
			require.NoError(t, err)
			assert.NotEqual(t, testPlain, pair.RefreshToken)
			claims, err := signer.Verify(pair.AccessToken, testNow)
			require.NoError(t, err)
			assert.Equal(t, token.ChainID, claims.ChainID, "the same chain")
			assert.Equal(t, []uint64{token.ID}, repo.rotated)
			assert.Equal(t, biz.ReuseGrace, repo.grace)
			assert.Empty(t, repo.revoked)
			assert.Empty(t, log.String())
		})
	}
}

// TestRefreshReuseGraceState 检查宽限期里也要看账号和租户：停用了、到期了的不发新的。
func TestRefreshReuseGraceState(t *testing.T) {
	disabledAccount, disabledTenant, expiredTenant := newAccount(t), newTenant(), newTenant()
	disabledAccount.Status = accountbiz.StatusDisabled
	disabledTenant.Status = tenantsbiz.StatusDisabled
	expiredTenant.ExpiresAt = &testNow
	for _, tt := range []struct {
		name    string
		account *accountbiz.Account
		tenant  *tenantsbiz.Tenant
		want    error
	}{
		{"account disabled", disabledAccount, newTenant(), biz.ErrAccountDisabled},
		{"tenant disabled", newAccount(t), disabledTenant, biz.ErrTenantDisabled},
		{"tenant expired", newAccount(t), expiredTenant, biz.ErrTenantExpired},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			token.UsedAt = &testNow
			repo := &fakeRepo{tokens: stored(token)}
			svc, _ := newTokenService(t, repo, &fakeAccounts{account: tt.account}, fakeTenants{tenant: tt.tenant})
			pair, err := issueToken(t, svc, t.Context(), refreshParams)
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, pair)
			assert.Empty(t, repo.rotated)
			assert.Empty(t, repo.revoked)
		})
	}
}

// TestRefreshDeadAndUsed 检查判断的顺序：过期的、作废的排在“用过”前面，这样的就算用过，也什么都不改，不去作废整条链。
func TestRefreshDeadAndUsed(t *testing.T) {
	usedAt := testNow.Add(-time.Minute)
	for _, tt := range []struct {
		name   string
		change func(token *biz.RefreshToken)
	}{
		{"expired and used", func(token *biz.RefreshToken) { token.ExpiresAt = testNow }},
		{"revoked and used", func(token *biz.RefreshToken) { token.RevokedAt = &usedAt }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			token.UsedAt = &usedAt
			tt.change(token)
			repo := &fakeRepo{tokens: stored(token)}
			svc, _ := newTokenService(t, repo, &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()})

			pair, err := issueToken(t, svc, t.Context(), refreshParams)
			require.ErrorIs(t, err, biz.ErrRefreshTokenInvalid)
			assert.Nil(t, pair)
			assert.Empty(t, repo.revoked, "the chain is left alone")
			assert.Empty(t, repo.rotated)
		})
	}
}

// TestRefreshReplayLog 检查用过的又拿来用时作废整条链，并记一条警告：里面有租户、账号、链的编号，没有 token 和它的哈希；
// 作废失败时警告也已经记下了。
func TestRefreshReplayLog(t *testing.T) {
	usedAt := testNow.Add(-time.Minute)
	for _, tt := range []struct {
		name      string
		revokeErr error
		want      error
	}{
		{"revoked", nil, biz.ErrRefreshTokenInvalid},
		{"revoking fails", errStorage, errStorage},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			token.UsedAt = &usedAt
			repo := &fakeRepo{tokens: stored(token), revokeErr: tt.revokeErr}
			var log bytes.Buffer
			svc, _ := newTokenService(t, repo, nil, nil, slog.New(slog.NewJSONHandler(&log, nil)))

			pair, err := issueToken(t, svc, t.Context(), refreshParams)
			require.ErrorIs(t, err, tt.want)
			assert.Nil(t, pair)
			assert.Equal(t, []string{token.ChainID}, repo.revoked)

			var line map[string]any
			require.NoError(t, json.Unmarshal(log.Bytes(), &line), log.String())
			delete(line, "time")
			assert.Equal(t, map[string]any{
				"level":       "WARN",
				"msg":         "used refresh token presented again, revoking its chain",
				"x-tenant-id": "7",
				"account_id":  float64(1001),
				"chain_id":    token.ChainID,
			}, line)
			assert.NotContains(t, log.String(), testPlain)
			assert.NotContains(t, log.String(), token.TokenHash)
		})
	}
}

// TestRevoke 检查退出作废的是 token 所在的链，用过的那一张也行；不认识的、过期的、作废的什么都不做，也不算错；
// 没传 token 返回 *mvalid.Error。
func TestRevoke(t *testing.T) {
	past := testNow.Add(-time.Minute)
	for _, tt := range []struct {
		name    string
		change  func(token *biz.RefreshToken)
		revoked bool
	}{
		{"unused", func(*biz.RefreshToken) {}, true},
		{"used", func(token *biz.RefreshToken) { token.UsedAt = &past }, true},
		{"expired", func(token *biz.RefreshToken) { token.ExpiresAt = testNow }, false},
		{"already revoked", func(token *biz.RefreshToken) { token.RevokedAt = &past }, false},
		{"unknown", func(token *biz.RefreshToken) { token.TokenHash = "another" }, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			tt.change(token)
			repo := &fakeRepo{tokens: stored(token)}
			svc, _ := newTokenService(t, repo, nil, nil)
			require.NoError(t, svc.Revoke(idbtest.Memory(t, t.Context()), &service.RevokeInput{Token: testPlain}))
			if tt.revoked {
				assert.Equal(t, []string{token.ChainID}, repo.revoked)
			} else {
				assert.Empty(t, repo.revoked)
			}
		})
	}

	svc, _ := newTokenService(t, nil, nil, nil)
	assert.Equal(t, []string{"token"}, invalidFields(t, svc.Revoke(idbtest.Memory(t, t.Context()), &service.RevokeInput{})))
}

// TestStorageErrors 检查找租户、找账号、找 refresh token 出错（如连不上库）时原样返回，
// 不当成登录名或密码不对、token 不能用，退出也不当成成功。
func TestStorageErrors(t *testing.T) {
	ctx := t.Context()

	svc, _ := newTokenService(t, &fakeRepo{}, &fakeAccounts{}, fakeTenants{err: errStorage})
	_, err := issueToken(t, svc, ctx, login(testPassword))
	require.ErrorIs(t, err, errStorage, "finding the tenant fails")
	assert.NotErrorIs(t, err, biz.ErrInvalidCredentials)

	svc, _ = newTokenService(t, &fakeRepo{}, &fakeAccounts{err: errStorage}, fakeTenants{tenant: newTenant()})
	_, err = issueToken(t, svc, ctx, login(testPassword))
	require.ErrorIs(t, err, errStorage, "finding the account fails")
	assert.NotErrorIs(t, err, biz.ErrInvalidCredentials)

	svc, _ = newTokenService(t, &fakeRepo{findErr: errStorage}, &fakeAccounts{}, fakeTenants{})
	_, err = issueToken(t, svc, ctx, refreshParams)
	require.ErrorIs(t, err, errStorage, "finding the refresh token fails")
	assert.NotErrorIs(t, err, biz.ErrRefreshTokenInvalid)
	require.ErrorIs(t, svc.Revoke(idbtest.Memory(t, ctx), &service.RevokeInput{Token: testPlain}), errStorage)

	svc, _ = newTokenService(t, &fakeRepo{tokens: stored(issued()), revokeErr: errStorage}, nil, nil)
	require.ErrorIs(t, svc.Revoke(idbtest.Memory(t, ctx), &service.RevokeInput{Token: testPlain}), errStorage, "revoking the chain fails")
}

// TestPasswordLoginSaveFails 检查 refresh token 存不进去时登录失败，不把没存的 token 交出去。
func TestPasswordLoginSaveFails(t *testing.T) {
	svc, _ := newTokenService(t, &fakeRepo{saveErr: errStorage}, &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()})
	pair, err := issueToken(t, svc, t.Context(), login(testPassword))
	require.ErrorIs(t, err, errStorage)
	assert.Nil(t, pair)
}

// TestRefreshStorageErrors 检查续期的每一步读写出错时原样返回：不当成 token 不能用、账号或租户停用，也不交出新的 token。
func TestRefreshStorageErrors(t *testing.T) {
	usedAt := testNow.Add(-time.Minute)
	for _, tt := range []struct {
		name     string
		usedAt   *time.Time
		repo     *fakeRepo
		accounts *fakeAccounts
		tenants  fakeTenants
	}{
		{"revoking a replayed chain", &usedAt, &fakeRepo{revokeErr: errStorage}, &fakeAccounts{}, fakeTenants{}},
		{"finding the account", nil, &fakeRepo{}, &fakeAccounts{err: errStorage}, fakeTenants{}},
		{"finding the tenant", nil, &fakeRepo{}, &fakeAccounts{account: newAccount(t)}, fakeTenants{err: errStorage}},
		{"rotating", nil, &fakeRepo{rotateErr: errStorage}, &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			token := issued()
			token.UsedAt = tt.usedAt
			tt.repo.tokens = stored(token)
			svc, _ := newTokenService(t, tt.repo, tt.accounts, tt.tenants)
			pair, err := issueToken(t, svc, t.Context(), refreshParams)
			require.ErrorIs(t, err, errStorage)
			for _, not := range []error{biz.ErrRefreshTokenInvalid, biz.ErrAccountDisabled, biz.ErrTenantDisabled} {
				assert.NotErrorIs(t, err, not)
			}
			assert.Nil(t, pair)
		})
	}
}

// TestTime 检查存的时间是 UTC、截到微秒，时钟带时区和纳秒时也一样。
func TestTime(t *testing.T) {
	local := time.Date(2026, 12, 24, 20, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	repo := &fakeRepo{}
	signer, err := iauth.NewTokenSigner([]byte("0123456789abcdef0123456789abcdef"), time.Hour)
	require.NoError(t, err)
	svc := service.NewTokenService(biz.NewTokenUsecase(repo, signer, testRefreshTTL, nil,
		biz.WithClock(func() time.Time { return local })), &fakeAccounts{account: newAccount(t)}, fakeTenants{tenant: newTenant()})
	_, err = issueToken(t, svc, t.Context(), login(testPassword))
	require.NoError(t, err)
	want := time.Date(2026, 12, 24, 12, 0, 0, 123456000, time.UTC)
	require.Len(t, repo.saved, 1)
	assert.Equal(t, want, repo.saved[0].CreatedAt)
	assert.Equal(t, want.Add(testRefreshTTL), repo.saved[0].ExpiresAt)
}

// issueToken 通过登录服务执行完整的登录或续期。
func issueToken(t *testing.T, svc *service.TokenService, ctx context.Context, p biz.IssueTokenParams) (*service.TokenOutput, error) {
	in := service.IssueTokenInput(p)
	return svc.IssueToken(idbtest.Memory(t, ctx), &in)
}
