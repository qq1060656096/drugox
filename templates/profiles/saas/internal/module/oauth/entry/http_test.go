package entry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/oklog/ulid/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	plain "github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	accountdata "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// 两个接口的地址。
const (
	tokenPath  = "/oauth/token"
	revokePath = "/oauth/revoke"
)

// 测试用的两种 token 的有效期，和 config/config.yaml 里的一样。
const (
	accessTTL  = time.Hour
	refreshTTL = 720 * time.Hour
)

// 测试里的租户编号、老张的登录名和密码。
const (
	gsCode        = "GS000001"
	zhangMobile   = "13800000000"
	zhangPassword = "correct horse 1"
	wrongPassword = "wrong horse 1"
)

// testSecret 是测试用的签名密钥，32 个字节。
var testSecret = []byte("0123456789abcdef0123456789abcdef")

// start 是假钟开始的时刻，带着微秒：存进库再读出来一微秒都不差；access token 里的时间只到秒。
var start = time.Date(2026, time.December, 21, 12, 0, 0, 123456000, time.UTC)

// clock 是能往前拨的假钟：不拨就一直停在同一个时刻。可以并发使用。
type clock struct {
	mu  sync.Mutex
	now time.Time
}

// Now 返回假钟现在的时刻。
func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

// Advance 把假钟往前拨 d。
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// 密码的哈希算得慢（Argon2id），同一个密码整个测试进程只算一次。
var (
	hashMu sync.Mutex
	hashes = map[string]string{}
)

// hashOf 返回密码 plain 的哈希。
func hashOf(t *testing.T, plain string) string {
	t.Helper()
	hashMu.Lock()
	defer hashMu.Unlock()
	if hash, ok := hashes[plain]; ok {
		return hash
	}
	hash, err := iauth.HashPassword(plain)
	require.NoError(t, err)
	hashes[plain] = hash
	return hash
}

// sha256Hex 返回 s 的 SHA-256，十六进制小写。测试自己算一遍，不用被测的代码。
func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// newMux 返回挂好请求编号、语言协商两个中间件的路由，上面还没有接口。
// 和 app 一样先加载 mhttpx、mvalid 的翻译，再加载本模块的翻译（测试的当前目录是 entry/）；默认语言是 zh-CN。
func newMux(t *testing.T) *chi.Mux {
	t.Helper()
	tr, err := mlang.New(mlang.Config{SourceLanguage: "en", DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(mhttpx.TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	require.NoError(t, tr.Load(os.DirFS("../translations")))
	r := chi.NewRouter()
	r.Use(mhttpx.RequestID, tr.Middleware)
	return r
}

// newRouter 用 svc 组装 HTTP 接口，注册在 newMux 的路由上。
func newRouter(t *testing.T, middleware func(http.Handler) http.Handler, svc *service.TokenService) http.Handler {
	t.Helper()
	r := newMux(t)
	r.Use(middleware)
	NewHTTP(svc).Routes(r)
	return r
}

// fixture 是一个测试的临时公共库，和建在它上面的整个登录模块：账号、租户两个模块用真的，钟是能拨的假钟。
type fixture struct {
	dbs    *mdb.Manager
	router http.Handler
	clock  *clock               // 业务规则用的钟
	signer *iauth.TokenSigner   // 和业务规则用的是同一个，测试拿它验 access token、签 access token
	auth   *service.AuthService // 鉴权服务，用的是真的时间，不是 clock
	log    *bytes.Buffer        // 业务规则写的日志，一行一条 JSON
}

// newFixture 建一个执行过迁移的临时库，在上面组装账号、租户两个模块的查询和登录模块的各层。
func newFixture(t *testing.T) *fixture {
	t.Helper()
	dbs, _ := plain.Open(t)
	signer, err := iauth.NewTokenSigner(testSecret, accessTTL)
	require.NoError(t, err)
	f := &fixture{dbs: dbs, clock: &clock{now: start}, signer: signer, log: new(bytes.Buffer)}

	a := &app.App{DB: dbs}
	accounts, err := account.NewUsecase(a)
	require.NoError(t, err)
	tenantUC, err := tenants.NewUsecase(a)
	require.NoError(t, err)
	uc := biz.NewTokenUsecase(data.NewRefreshTokenRepo(), signer, refreshTTL,
		slog.New(slog.NewJSONHandler(f.log, nil)), biz.WithClock(f.clock.Now))
	f.router = newRouter(t, idbtest.Middleware(f.dbs), service.NewTokenService(uc, accounts, tenantUC))
	f.auth = service.NewAuthService(biz.NewAuthUsecase(signer), accounts, tenantUC)
	return f
}

// exec 直接在库上执行一条插入、修改或删除的语句，要正好改到一行。
func (f *fixture) exec(t *testing.T, query string, args ...any) {
	t.Helper()
	res := f.dbs.MustDefault().DB().WithContext(t.Context()).Exec(query, args...)
	require.NoError(t, res.Error)
	require.EqualValues(t, 1, res.RowsAffected, "one row is changed")
}

// queryID 执行一条只返回一个 id 的查询，查不到就让测试失败。
func (f *fixture) queryID(t *testing.T, query string, args ...any) uint64 {
	t.Helper()
	var id uint64
	require.NoError(t, f.dbs.MustDefault().DB().WithContext(t.Context()).Raw(query, args...).Scan(&id).Error)
	require.NotZero(t, id)
	return id
}

// addTenant 直接往表 tenant 里插一家租户，编号是 code，返回它的 id。
// 状态写明是启用、不到期：租户的 Usable 把状态不是启用的都当停用。
func (f *fixture) addTenant(t *testing.T, code string) uint64 {
	t.Helper()
	at := f.clock.Now()
	f.exec(t, "INSERT INTO tenant (tenant_code, name, status, time_zone, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)",
		code, "甲超市", tenantsbiz.StatusEnabled, "Asia/Shanghai", at, at)
	return f.queryID(t, "SELECT tenant_id FROM tenant WHERE tenant_code = ?", code)
}

// addAccount 用账号模块的 AccountUsecase.CreateInternal 给租户 tenantID 建一个内部账号，密码是 plain，返回它的 id 和编号。
func (f *fixture) addAccount(t *testing.T, tenantID uint64, loginName, plain string) *accountbiz.Account {
	t.Helper()
	hash := hashOf(t, plain)
	var created *accountbiz.Account
	require.NoError(t, idb.Public.Transaction(idb.Public.WithDB(t.Context(), f.dbs.MustDefault().DB()), func(ctx context.Context) error {
		var err error
		created, err = accountbiz.NewAccountUsecase(accountdata.NewAccountRepo()).CreateInternal(ctx, accountbiz.CreateInternalParams{
			TenantID:      tenantID,
			LoginName:     loginName,
			LoginNameType: accountbiz.LoginNameMobile,
			PasswordHash:  hash,
			Now:           f.clock.Now(),
		})
		return err
	}))
	require.NotNil(t, created)
	return created
}

// addExternalAccount 直接往表里插一个租户 tenantID 的外部账号（类型 2），密码是 plain，返回它的 id：
// 项目里还没有建外部账号的代码。
func (f *fixture) addExternalAccount(t *testing.T, tenantID uint64, loginName, plain string) uint64 {
	t.Helper()
	at := f.clock.Now()
	f.exec(t, `INSERT INTO tenant_account (tenant_id, account_type, login_name, login_name_type, code, password_hash,
		status, is_del, credential_version, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, 0, 1, ?, ?)`,
		tenantID, accountbiz.TypeExternal, loginName, accountbiz.LoginNameMobile, "C0000001", hashOf(t, plain),
		accountbiz.StatusEnabled, at, at)
	return f.queryID(t, "SELECT account_id FROM tenant_account WHERE tenant_id = ? AND account_type = ? AND login_name = ?",
		tenantID, accountbiz.TypeExternal, loginName)
}

// deleteAccount 删掉账号 id：is_del 写它自己的 id，和 deleted_at 一起改。
func (f *fixture) deleteAccount(t *testing.T, id uint64) {
	t.Helper()
	f.exec(t, "UPDATE tenant_account SET is_del = account_id, deleted_at = ? WHERE account_id = ?", f.clock.Now(), id)
}

// tokenRow 是测试里从表 tenant_refresh_token 读回来的一行。列名在这里另写一遍，不用 data 包里的结构体。
// 库里可以是 NULL 的列用指针，NULL 读出来是 nil。
type tokenRow struct {
	ID        uint64     `gorm:"column:refresh_token_id"`
	TokenHash string     `gorm:"column:token_hash"`
	TenantID  uint64     `gorm:"column:tenant_id"`
	AccountID uint64     `gorm:"column:account_id"`
	ChainID   string     `gorm:"column:chain_id"`
	ExpiresAt time.Time  `gorm:"column:expires_at"`
	UsedAt    *time.Time `gorm:"column:used_at"`
	RevokedAt *time.Time `gorm:"column:revoked_at"`
	CreatedAt time.Time  `gorm:"column:created_at"`
}

// rows 返回表 tenant_refresh_token 里所有的行，按 id 从小到大。
func (f *fixture) rows(t *testing.T) []tokenRow {
	t.Helper()
	var rows []tokenRow
	require.NoError(t, f.dbs.MustDefault().DB().WithContext(t.Context()).Table("tenant_refresh_token").Order("refresh_token_id").Find(&rows).Error)
	return rows
}

// row 返回原文是 plain 的那张 refresh token 在库里的那一行：按哈希找，哈希在测试里自己算。找不到就让测试失败。
func (f *fixture) row(t *testing.T, plain string) tokenRow {
	t.Helper()
	hash := sha256Hex(plain)
	for _, row := range f.rows(t) {
		if row.TokenHash == hash {
			return row
		}
	}
	require.FailNow(t, "no row holds the hash of this refresh token")
	return tokenRow{}
}

// formRequest 返回把 values 当表单发给 path 的请求。
func formRequest(path string, values url.Values) *http.Request {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return req
}

// serve 把请求 req 交给 h 处理，返回响应。
func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// passwordForm 返回用密码登录的表单。
func passwordForm(tenantCode, username, password string) url.Values {
	return url.Values{
		"grant_type":  {"password"},
		"tenant_code": {tenantCode},
		"username":    {username},
		"password":    {password},
	}
}

// refreshForm 返回用 refresh token 续期的表单。
func refreshForm(token string) url.Values {
	return url.Values{"grant_type": {"refresh_token"}, "refresh_token": {token}}
}

// post 把 values 当表单发给 path。
func (f *fixture) post(path string, values url.Values) *httptest.ResponseRecorder {
	return serve(f.router, formRequest(path, values))
}

// login 用租户编号、登录名、密码登录。
func (f *fixture) login(tenantCode, username, password string) *httptest.ResponseRecorder {
	return f.post(tokenPath, passwordForm(tenantCode, username, password))
}

// refresh 拿 refresh token 续期。
func (f *fixture) refresh(token string) *httptest.ResponseRecorder {
	return f.post(tokenPath, refreshForm(token))
}

// revoke 拿 refresh token 退出。
func (f *fixture) revoke(token string) *httptest.ResponseRecorder {
	return f.post(revokePath, url.Values{"token": {token}})
}

// claims 用同一个签名密钥验 out 里的 access token，按假钟现在的时刻判过没过期，返回里面的内容。
func (f *fixture) claims(t *testing.T, out service.TokenOutput) iauth.Claims {
	t.Helper()
	c, err := f.signer.Verify(out.AccessToken, f.clock.Now())
	require.NoError(t, err)
	return c
}

// checkNoStore 检查响应带着不让缓存的两个头。
func checkNoStore(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
	assert.Equal(t, "no-cache", rec.Header().Get("Pragma"))
}

// tokens 检查 rec 是登录、续期成功的响应：200、JSON、不让缓存，正好四项，token_type 是 Bearer，
// expires_in 是 access token 有效期的秒数。返回这四项。
func tokens(t *testing.T, rec *httptest.ResponseRecorder) service.TokenOutput {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	checkNoStore(t, rec)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	var fields map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &fields), rec.Body.String())
	assert.Len(t, fields, 4, rec.Body.String())
	for _, key := range []string{"access_token", "token_type", "expires_in", "refresh_token"} {
		assert.Contains(t, fields, key)
	}

	var out service.TokenOutput
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	assert.NotEmpty(t, out.AccessToken)
	assert.Equal(t, "Bearer", out.TokenType)
	assert.Equal(t, int(accessTTL/time.Second), out.ExpiresIn)
	assert.NotEmpty(t, out.RefreshToken)
	return out
}

// failure 是 OAuth 形状的失败响应里的四项。
type failure struct {
	Error            string `json:"error"`
	ErrorDescription string `json:"error_description"`
	Code             string `json:"code"`
	RequestID        string `json:"request_id"`
}

// failed 检查 rec 是 OAuth 形状的失败响应：400、JSON、不让缓存，正好四项，error 是 wantError、code 是 wantCode，
// request_id 和响应头 X-Request-ID 是同一个。返回这四项。
func failed(t *testing.T, rec *httptest.ResponseRecorder, wantError, wantCode string) failure {
	t.Helper()
	require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
	checkNoStore(t, rec)
	assert.Equal(t, "application/json", rec.Header().Get("Content-Type"))

	var fields map[string]any
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &fields), rec.Body.String())
	assert.Len(t, fields, 4, rec.Body.String())
	for _, key := range []string{"error", "error_description", "code", "request_id"} {
		assert.Contains(t, fields, key)
	}

	var out failure
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &out), rec.Body.String())
	assert.Equal(t, wantError, out.Error, rec.Body.String())
	assert.Equal(t, wantCode, out.Code, rec.Body.String())
	assert.NotEmpty(t, out.ErrorDescription)
	assert.NotEmpty(t, out.RequestID)
	assert.Equal(t, rec.Header().Get("X-Request-ID"), out.RequestID)
	return out
}

// checkRevoked 检查 rec 是退出成功的响应：200、没有内容、不让缓存。
func checkRevoked(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	assert.Empty(t, rec.Body.String())
	checkNoStore(t, rec)
}

// TestLogin 检查登录成功：返回的四项都在；access token 能验过，里面每一项都和库里的账号、租户一样；
// 库里多一行 refresh token，存的是哈希，没有原文；链的编号和 access token 里的是同一个 ULID；过期时间是现在加 refresh_ttl。
func TestLogin(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	// 凭证版本改成不是默认值的 3：token 里的要是库里现在的
	f.exec(t, "UPDATE tenant_account SET credential_version = 3 WHERE account_id = ?", zhang.ID)

	out := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))

	claims := f.claims(t, out)
	assert.Equal(t, zhang.ID, claims.AccountID)
	assert.Equal(t, zhangMobile, claims.LoginName)
	assert.Equal(t, accountbiz.TypeInternal, claims.AccountType)
	assert.Equal(t, zhang.Code, claims.AccountCode)
	assert.Equal(t, "00000001", claims.AccountCode)
	assert.Equal(t, tenantID, claims.TenantID)
	assert.Equal(t, gsCode, claims.TenantCode)
	assert.Equal(t, uint32(3), claims.CredentialVersion)
	// access token 里的时间只到秒
	issuedAt := start.Truncate(time.Second)
	assert.True(t, claims.IssuedAt.Equal(issuedAt), "issued at %s, want %s", claims.IssuedAt, issuedAt)
	assert.True(t, claims.ExpiresAt.Equal(issuedAt.Add(accessTTL)), "expires at %s", claims.ExpiresAt)

	rows := f.rows(t)
	require.Len(t, rows, 1)
	row := rows[0]
	assert.Equal(t, sha256Hex(out.RefreshToken), row.TokenHash, "the row holds the hash")
	assert.NotEqual(t, out.RefreshToken, row.TokenHash, "not the refresh token itself")
	assert.Equal(t, tenantID, row.TenantID)
	assert.Equal(t, zhang.ID, row.AccountID)
	_, err := ulid.ParseStrict(claims.ChainID)
	require.NoError(t, err, "the chain id in the access token is a ULID")
	assert.Equal(t, claims.ChainID, row.ChainID, "chain_id is the same ULID as in the access token")
	assert.True(t, row.CreatedAt.Equal(start), "created_at is %s, want %s", row.CreatedAt, start)
	assert.True(t, row.ExpiresAt.Equal(start.Add(refreshTTL)), "expires_at is %s, want now plus refresh_ttl", row.ExpiresAt)
	assert.Nil(t, row.UsedAt)
	assert.Nil(t, row.RevokedAt)
}

// TestLoginTenantCodeAndSpaces 检查租户编号写成小写也能登录；租户编号、登录名首尾的空格不算；登录名是手机号时，
// 中间带空格、横线、前面带 +86 也能登录；密码原样用，多一个空格就不对。
func TestLoginTenantCodeAndSpaces(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)

	for _, values := range []url.Values{
		passwordForm("gs000001", zhangMobile, zhangPassword),
		passwordForm("  GS000001 ", " "+zhangMobile+"\t", zhangPassword),
		passwordForm(gsCode, "138 0000 0000", zhangPassword),
		passwordForm(gsCode, "+8613800000000", zhangPassword),
		passwordForm(gsCode, " +86 138-0000-0000 ", zhangPassword),
	} {
		claims := f.claims(t, tokens(t, f.post(tokenPath, values)))
		assert.Equal(t, gsCode, claims.TenantCode, "the code as stored")
		assert.Equal(t, zhang.ID, claims.AccountID)
		assert.Equal(t, zhangMobile, claims.LoginName, "the login name as stored")
	}

	failed(t, f.login(gsCode, zhangMobile, zhangPassword+" "), "invalid_grant", "INVALID_CREDENTIALS")
	failed(t, f.login(gsCode, zhangMobile, " "+zhangPassword), "invalid_grant", "INVALID_CREDENTIALS")
}

// TestLoginInvalidCredentials 检查密码不对、租户编号不存在、登录名不存在、账号没有密码：都是 INVALID_CREDENTIALS，
// 返回的内容除了 request_id 一模一样，库里没有发出 refresh token。
func TestLoginInvalidCredentials(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	// 一个没有密码的账号：password_hash 是 NULL
	noPassword := f.addAccount(t, tenantID, "13900000000", zhangPassword)
	f.exec(t, "UPDATE tenant_account SET password_hash = NULL WHERE account_id = ?", noPassword.ID)

	var first failure
	for i, tt := range []struct {
		name                           string
		tenantCode, username, password string
	}{
		{"wrong password", gsCode, zhangMobile, wrongPassword},
		{"no such tenant code", "GS999999", zhangMobile, zhangPassword},
		{"no such login name", gsCode, "13700000000", zhangPassword},
		{"account without a password", gsCode, "13900000000", zhangPassword},
	} {
		got := failed(t, f.login(tt.tenantCode, tt.username, tt.password), "invalid_grant", "INVALID_CREDENTIALS")
		assert.Equal(t, "登录名或密码不对", got.ErrorDescription, tt.name)
		got.RequestID = "" // 每次请求的编号不一样，别的都要一样
		if i == 0 {
			first = got
			continue
		}
		assert.Equal(t, first, got, tt.name)
	}
	assert.Empty(t, f.rows(t), "no refresh token is issued")
}

// TestLoginExternalAccount 检查登录只在内部账号里找人：外部账号（类型 2）登录名和密码都对也登不了，
// 请求里多带一个 account_type=2 也一样；同一家里内部、外部账号用同一个登录名、不同的密码时，
// 用内部账号的密码拿到的是内部账号的 token，用外部账号的密码登不了。
func TestLoginExternalAccount(t *testing.T) {
	const externalPassword = "battery staple 2"
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addExternalAccount(t, tenantID, zhangMobile, externalPassword)

	// 只有外部账号用这个登录名
	failed(t, f.login(gsCode, zhangMobile, externalPassword), "invalid_grant", "INVALID_CREDENTIALS")
	withType := passwordForm(gsCode, zhangMobile, externalPassword)
	withType.Set("account_type", "2")
	failed(t, f.post(tokenPath, withType), "invalid_grant", "INVALID_CREDENTIALS")
	assert.Empty(t, f.rows(t))

	// 再建一个内部账号，同一个登录名、不同的密码
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	claims := f.claims(t, tokens(t, f.login(gsCode, zhangMobile, zhangPassword)))
	assert.Equal(t, zhang.ID, claims.AccountID, "the token is for the internal account")
	assert.Equal(t, accountbiz.TypeInternal, claims.AccountType)

	failed(t, f.login(gsCode, zhangMobile, externalPassword), "invalid_grant", "INVALID_CREDENTIALS")
	failed(t, f.post(tokenPath, withType), "invalid_grant", "INVALID_CREDENTIALS")

	// 多带的 account_type 不起作用：密码换成内部账号的，拿到的还是内部账号的 token
	withType.Set("password", zhangPassword)
	claims = f.claims(t, tokens(t, f.post(tokenPath, withType)))
	assert.Equal(t, zhang.ID, claims.AccountID)
	assert.Equal(t, accountbiz.TypeInternal, claims.AccountType)
}

// TestLoginSameNameInTwoTenants 检查两家租户里有同一个登录名：用哪家的编号登录，拿到的就是哪家的账号，密码也只认那一家的；
// 续期还是原来那家。请求里带着别家的租户 ID 也不算。
func TestLoginSameNameInTwoTenants(t *testing.T) {
	const otherPassword = "battery staple 2"
	f := newFixture(t)
	tenantA, tenantB := f.addTenant(t, "GS000001"), f.addTenant(t, "GS000002")
	inA := f.addAccount(t, tenantA, zhangMobile, zhangPassword)
	inB := f.addAccount(t, tenantB, zhangMobile, otherPassword)
	require.NotEqual(t, inA.ID, inB.ID)

	for _, tt := range []struct {
		code, password string
		tenantID       uint64
		accountID      uint64
		another        uint64 // 请求里带的别家的租户 ID
	}{
		{"GS000001", zhangPassword, tenantA, inA.ID, tenantB},
		{"GS000002", otherPassword, tenantB, inB.ID, tenantA},
	} {
		// 发请求，ctx 里带着别家的租户，就像前面有中间件把它放进去了
		send := func(values url.Values) *httptest.ResponseRecorder {
			req := formRequest(tokenPath, values)
			return serve(f.router, req.WithContext(mtenant.WithID(req.Context(), strconv.FormatUint(tt.another, 10))))
		}
		out := tokens(t, send(passwordForm(tt.code, zhangMobile, tt.password)))
		claims := f.claims(t, out)
		assert.Equal(t, tt.tenantID, claims.TenantID, tt.code)
		assert.Equal(t, tt.accountID, claims.AccountID, tt.code)

		claims = f.claims(t, tokens(t, send(refreshForm(out.RefreshToken))))
		assert.Equal(t, tt.tenantID, claims.TenantID, tt.code)
		assert.Equal(t, tt.accountID, claims.AccountID, tt.code)
	}
	failed(t, f.login("GS000001", zhangMobile, otherPassword), "invalid_grant", "INVALID_CREDENTIALS")
	failed(t, f.login("GS000002", zhangMobile, zhangPassword), "invalid_grant", "INVALID_CREDENTIALS")
}

// TestLoginAccountDisabled 检查账号停用：密码对报 ACCOUNT_DISABLED，密码不对报 INVALID_CREDENTIALS。
func TestLoginAccountDisabled(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", accountbiz.StatusDisabled, zhang.ID)

	got := failed(t, f.login(gsCode, zhangMobile, zhangPassword), "invalid_grant", "ACCOUNT_DISABLED")
	assert.Equal(t, "账号已停用", got.ErrorDescription)
	failed(t, f.login(gsCode, zhangMobile, wrongPassword), "invalid_grant", "INVALID_CREDENTIALS")
	assert.Empty(t, f.rows(t))
}

// TestLoginTenantState 检查租户停用报 TENANT_DISABLED；租户到期报 TENANT_EXPIRED，到期时间正好等于现在也算到期；
// 到期时间在将来能登录。密码不对的时候不说租户停没停用、到没到期。
func TestLoginTenantState(t *testing.T) {
	f := newFixture(t)
	now := f.clock.Now()

	disabled := f.addTenant(t, "GS000001")
	f.exec(t, "UPDATE tenant SET status = ? WHERE tenant_id = ?", tenantsbiz.StatusDisabled, disabled)
	expired := f.addTenant(t, "GS000002")
	f.exec(t, "UPDATE tenant SET expires_at = ? WHERE tenant_id = ?", now.Add(-time.Hour), expired)
	expiring := f.addTenant(t, "GS000003") // 到期时间正好等于现在
	f.exec(t, "UPDATE tenant SET expires_at = ? WHERE tenant_id = ?", now, expiring)
	valid := f.addTenant(t, "GS000004")
	f.exec(t, "UPDATE tenant SET expires_at = ? WHERE tenant_id = ?", now.Add(time.Hour), valid)
	for _, tenantID := range []uint64{disabled, expired, expiring, valid} {
		f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	}

	got := failed(t, f.login("GS000001", zhangMobile, zhangPassword), "invalid_grant", "TENANT_DISABLED")
	assert.Equal(t, "租户已停用", got.ErrorDescription)
	for _, code := range []string{"GS000002", "GS000003"} {
		got = failed(t, f.login(code, zhangMobile, zhangPassword), "invalid_grant", "TENANT_EXPIRED")
		assert.Equal(t, "租户已到期", got.ErrorDescription, code)
	}
	for _, code := range []string{"GS000001", "GS000002"} {
		failed(t, f.login(code, zhangMobile, wrongPassword), "invalid_grant", "INVALID_CREDENTIALS")
	}
	assert.Empty(t, f.rows(t))

	claims := f.claims(t, tokens(t, f.login("GS000004", zhangMobile, zhangPassword)))
	assert.Equal(t, valid, claims.TenantID)
	assert.Equal(t, "GS000004", claims.TenantCode)
}

// TestLoginDeletedAccount 检查账号的 is_del 大于 0：INVALID_CREDENTIALS。
func TestLoginDeletedAccount(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	f.deleteAccount(t, zhang.ID)

	failed(t, f.login(gsCode, zhangMobile, zhangPassword), "invalid_grant", "INVALID_CREDENTIALS")
	assert.Empty(t, f.rows(t))
}

// TestTokenBadRequest 检查请求不对：少传字段、请求体发的是 JSON 不是表单、表单解析不了，都是 400、invalid_request；
// grant_type 不认识是 400、unsupported_grant_type。值只从请求体的表单里取，写在地址的问号后面不算。不连库。
func TestTokenBadRequest(t *testing.T) {
	router := newRouter(t, idbtest.MemoryMiddleware(t), service.NewTokenService(biz.NewTokenUsecase(nil, nil, refreshTTL, nil), nil, nil))

	full := passwordForm(gsCode, zhangMobile, zhangPassword)
	// without 返回去掉 key 这一项的登录表单
	without := func(key string) url.Values {
		values := url.Values{}
		for k, v := range full {
			if k != key {
				values[k] = v
			}
		}
		return values
	}
	jsonBody := httptest.NewRequest(http.MethodPost, tokenPath, strings.NewReader(
		`{"grant_type":"password","tenant_code":"GS000001","username":"13800000000","password":"correct horse 1"}`))
	jsonBody.Header.Set("Content-Type", "application/json")
	malformed := httptest.NewRequest(http.MethodPost, tokenPath, strings.NewReader("grant_type=%zz"))
	malformed.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	for _, tt := range []struct {
		name            string
		req             *http.Request
		wantError       string
		wantDescription string
	}{
		{"empty form", formRequest(tokenPath, url.Values{}), "invalid_request", "参数缺失或不对"},
		{"no grant_type", formRequest(tokenPath, without("grant_type")), "invalid_request", "参数缺失或不对"},
		{"no tenant_code", formRequest(tokenPath, without("tenant_code")), "invalid_request", "参数缺失或不对"},
		{"no username", formRequest(tokenPath, without("username")), "invalid_request", "参数缺失或不对"},
		{"no password", formRequest(tokenPath, without("password")), "invalid_request", "参数缺失或不对"},
		{"blank tenant_code", formRequest(tokenPath, passwordForm("  ", zhangMobile, zhangPassword)), "invalid_request", "参数缺失或不对"},
		{"refresh without refresh_token", formRequest(tokenPath, url.Values{"grant_type": {"refresh_token"}}), "invalid_request", "参数缺失或不对"},
		{"values in the query string", formRequest(tokenPath+"?"+full.Encode(), url.Values{}), "invalid_request", "参数缺失或不对"},
		{"json body", jsonBody, "invalid_request", "参数缺失或不对"},
		{"malformed form", malformed, "invalid_request", "参数缺失或不对"},
		{"nul in username", formRequest(tokenPath, passwordForm(gsCode, "a\x00b", zhangPassword)), "invalid_request", "参数缺失或不对"},
		{"username not utf-8", formRequest(tokenPath, passwordForm(gsCode, "a\xffb", zhangPassword)), "invalid_request", "参数缺失或不对"},
		{"body too large", formRequest(tokenPath, passwordForm(gsCode, zhangMobile, strings.Repeat("a", mhttpx.MaxBodyBytes))), "invalid_request", "参数缺失或不对"},
		{"unknown grant_type", formRequest(tokenPath, url.Values{"grant_type": {"client_credentials"}}), "unsupported_grant_type", "不支持这种 grant_type"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := failed(t, serve(router, tt.req), tt.wantError, "VALIDATION_FAILED")
			assert.Equal(t, tt.wantDescription, got.ErrorDescription)
		})
	}
}

// TestLoginTwice 检查登录两次是两条不同的链。
func TestLoginTwice(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)

	first := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	second := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	assert.NotEqual(t, first.RefreshToken, second.RefreshToken)
	assert.NotEqual(t, f.claims(t, first).ChainID, f.claims(t, second).ChainID)

	rows := f.rows(t)
	require.Len(t, rows, 2)
	assert.NotEqual(t, rows[0].ChainID, rows[1].ChainID)
}

// TestErrorDescriptionLanguage 把失败的对照表逐行过一遍：error、code 不翻译；error_description 默认是中文，
// 带 Accept-Language: en 时是英文原文。
func TestErrorDescriptionLanguage(t *testing.T) {
	f := newFixture(t)
	usable := f.addTenant(t, "GS000001")
	f.addAccount(t, usable, zhangMobile, zhangPassword)
	stopped := f.addAccount(t, usable, "13900000000", zhangPassword)
	f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", accountbiz.StatusDisabled, stopped.ID)
	disabled := f.addTenant(t, "GS000002")
	f.addAccount(t, disabled, zhangMobile, zhangPassword)
	f.exec(t, "UPDATE tenant SET status = ? WHERE tenant_id = ?", tenantsbiz.StatusDisabled, disabled)
	expired := f.addTenant(t, "GS000003")
	f.addAccount(t, expired, zhangMobile, zhangPassword)
	f.exec(t, "UPDATE tenant SET expires_at = ? WHERE tenant_id = ?", f.clock.Now(), expired)

	for _, tt := range []struct {
		name      string
		path      string
		values    url.Values
		wantError string
		wantCode  string
		zh, en    string
	}{
		{"missing parameter", tokenPath, url.Values{},
			"invalid_request", "VALIDATION_FAILED", "参数缺失或不对", "Missing or invalid parameter"},
		{"revoke without a token", revokePath, url.Values{},
			"invalid_request", "VALIDATION_FAILED", "参数缺失或不对", "Missing or invalid parameter"},
		{"unknown grant type", tokenPath, url.Values{"grant_type": {"client_credentials"}},
			"unsupported_grant_type", "VALIDATION_FAILED", "不支持这种 grant_type", "Unsupported grant type"},
		{"wrong password", tokenPath, passwordForm("GS000001", zhangMobile, wrongPassword),
			"invalid_grant", "INVALID_CREDENTIALS", "登录名或密码不对", "Wrong login name or password"},
		{"account disabled", tokenPath, passwordForm("GS000001", "13900000000", zhangPassword),
			"invalid_grant", "ACCOUNT_DISABLED", "账号已停用", "Account is disabled"},
		{"tenant disabled", tokenPath, passwordForm("GS000002", zhangMobile, zhangPassword),
			"invalid_grant", "TENANT_DISABLED", "租户已停用", "Tenant is disabled"},
		{"tenant expired", tokenPath, passwordForm("GS000003", zhangMobile, zhangPassword),
			"invalid_grant", "TENANT_EXPIRED", "租户已到期", "Tenant has expired"},
		{"refresh token invalid", tokenPath, refreshForm("not-a-refresh-token"),
			"invalid_grant", "REFRESH_TOKEN_INVALID", "登录已失效，请重新登录", "Login has expired, please sign in again"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := failed(t, f.post(tt.path, tt.values), tt.wantError, tt.wantCode)
			assert.Equal(t, tt.zh, got.ErrorDescription, "Chinese by default")

			req := formRequest(tt.path, tt.values)
			req.Header.Set("Accept-Language", "en")
			got = failed(t, serve(f.router, req), tt.wantError, tt.wantCode)
			assert.Equal(t, tt.en, got.ErrorDescription, "the English source text")
		})
	}
}

// TestRefresh 检查 R1 换出 R2：R1 的 used_at 有值；R2 和 R1 在同一条链上，有效期重新算；
// 新的 access token 能验过，链的编号没变。
func TestRefresh(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)

	first := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	chainID := f.claims(t, first).ChainID

	f.clock.Advance(time.Hour)
	refreshedAt := f.clock.Now()
	second := tokens(t, f.refresh(first.RefreshToken))
	assert.NotEqual(t, first.RefreshToken, second.RefreshToken)
	assert.NotEqual(t, first.AccessToken, second.AccessToken)

	claims := f.claims(t, second)
	assert.Equal(t, chainID, claims.ChainID, "the same chain")
	assert.Equal(t, zhang.ID, claims.AccountID)
	assert.Equal(t, tenantID, claims.TenantID)
	assert.True(t, claims.IssuedAt.Equal(refreshedAt.Truncate(time.Second)), "issued at %s", claims.IssuedAt)

	require.Len(t, f.rows(t), 2)
	r1, r2 := f.row(t, first.RefreshToken), f.row(t, second.RefreshToken)
	require.NotNil(t, r1.UsedAt, "R1 is marked used")
	assert.True(t, r1.UsedAt.Equal(refreshedAt), "used_at is %s, want %s", r1.UsedAt, refreshedAt)
	assert.Nil(t, r1.RevokedAt)
	assert.True(t, r1.ExpiresAt.Equal(start.Add(refreshTTL)), "R1 keeps its own expiry")

	assert.Equal(t, r1.ChainID, r2.ChainID, "R2 is on the chain of R1")
	assert.Equal(t, r1.TenantID, r2.TenantID)
	assert.Equal(t, r1.AccountID, r2.AccountID)
	assert.Nil(t, r2.UsedAt)
	assert.Nil(t, r2.RevokedAt)
	assert.True(t, r2.CreatedAt.Equal(refreshedAt))
	assert.True(t, r2.ExpiresAt.Equal(refreshedAt.Add(refreshTTL)), "R2 expires refresh_ttl after it is issued, not when R1 would")
}

// TestRefreshReuseGrace 检查 R1 用掉后，宽限期里又拿来续期：再发一对新的，前一对 R2 照样能续；日志里什么都没有。
// 正好到宽限期再拿来，REFRESH_TOKEN_INVALID，两次换出来的都作废。
func TestRefreshReuseGrace(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)

	first := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	second := tokens(t, f.refresh(first.RefreshToken))
	f.clock.Advance(biz.ReuseGrace - time.Microsecond)
	retried := tokens(t, f.refresh(first.RefreshToken))
	assert.NotEqual(t, second.RefreshToken, retried.RefreshToken)
	assert.Equal(t, f.claims(t, first).ChainID, f.claims(t, retried).ChainID, "the same chain")

	third := tokens(t, f.refresh(second.RefreshToken))
	fourth := tokens(t, f.refresh(retried.RefreshToken))
	assert.Len(t, f.rows(t), 5)
	assert.Empty(t, f.log.String())

	f.clock.Advance(time.Microsecond)
	failed(t, f.refresh(first.RefreshToken), "invalid_grant", "REFRESH_TOKEN_INVALID")
	assert.Contains(t, f.log.String(), "used refresh token presented again")
	for _, out := range []service.TokenOutput{third, fourth} {
		failed(t, f.refresh(out.RefreshToken), "invalid_grant", "REFRESH_TOKEN_INVALID")
	}
}

// TestRefreshReplay 检查用过的 R1 过了宽限期又被拿来用：REFRESH_TOKEN_INVALID，这条链上的行都作废了，再拿哪一张都不行；
// 同一个账号另一次登录的链不受影响，照常能续。日志里正好多一条警告，有租户、账号、链的编号，没有 token 和它的哈希。
func TestRefreshReplay(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)

	first := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	other := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)) // 另一次登录，另一条链
	f.clock.Advance(time.Minute)
	second := tokens(t, f.refresh(first.RefreshToken))
	third := tokens(t, f.refresh(second.RefreshToken)) // R3 是这条链上唯一没用过的
	chain := []string{first.RefreshToken, second.RefreshToken, third.RefreshToken}
	assert.Empty(t, f.log.String(), "nothing is logged for logging in and refreshing")

	f.clock.Advance(time.Minute)
	replayedAt := f.clock.Now()
	got := failed(t, f.refresh(first.RefreshToken), "invalid_grant", "REFRESH_TOKEN_INVALID")
	assert.Equal(t, "登录已失效，请重新登录", got.ErrorDescription)

	for _, plain := range chain {
		row := f.row(t, plain)
		require.NotNil(t, row.RevokedAt, "every row of the chain is revoked")
		assert.True(t, row.RevokedAt.Equal(replayedAt), "revoked_at is %s, want %s", row.RevokedAt, replayedAt)
	}

	// 日志：一条警告，说得出是谁、哪条链，没有 token
	var line map[string]any
	require.NoError(t, json.Unmarshal(f.log.Bytes(), &line), "exactly one line: %s", f.log)
	assert.Equal(t, "WARN", line["level"])
	assert.Equal(t, strconv.FormatUint(tenantID, 10), line[mtenant.Key])
	assert.EqualValues(t, zhang.ID, line["account_id"])
	assert.Equal(t, f.row(t, first.RefreshToken).ChainID, line["chain_id"])

	// 整条链都不能用了，没用过的 R3 也一样；已经作废的再拿来，什么都不改：作废的时间还是第一次那个
	f.clock.Advance(time.Minute)
	for _, plain := range chain {
		failed(t, f.refresh(plain), "invalid_grant", "REFRESH_TOKEN_INVALID")
		row := f.row(t, plain)
		require.NotNil(t, row.RevokedAt)
		assert.True(t, row.RevokedAt.Equal(replayedAt))
	}
	assert.Nil(t, f.row(t, third.RefreshToken).UsedAt)

	row := f.row(t, other.RefreshToken)
	assert.Nil(t, row.RevokedAt, "the other chain is not touched")
	assert.Nil(t, row.UsedAt)
	tokens(t, f.refresh(other.RefreshToken))
	assert.Len(t, f.rows(t), 5, "R1, R2, R3, and the two tokens of the other chain")

	for _, out := range []service.TokenOutput{first, second, third, other} {
		assert.NotContains(t, f.log.String(), out.RefreshToken)
		assert.NotContains(t, f.log.String(), sha256Hex(out.RefreshToken))
		assert.NotContains(t, f.log.String(), out.AccessToken)
	}
}

// TestRefreshExpiredOrUnknown 检查过期的（把钟拨过 refresh_ttl）、乱写的 refresh token：REFRESH_TOKEN_INVALID，库里什么都没改。
// 过期时间正好等于现在也算过期，差一微秒没到还能续。
func TestRefreshExpiredOrUnknown(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken

	f.clock.Advance(refreshTTL - time.Microsecond)
	r2 := tokens(t, f.refresh(r1)).RefreshToken

	f.clock.Advance(refreshTTL) // 正好到 R2 的过期时间
	failed(t, f.refresh(r2), "invalid_grant", "REFRESH_TOKEN_INVALID")
	f.clock.Advance(time.Hour)
	failed(t, f.refresh(r2), "invalid_grant", "REFRESH_TOKEN_INVALID")
	failed(t, f.refresh("not-a-refresh-token"), "invalid_grant", "REFRESH_TOKEN_INVALID")

	row := f.row(t, r2)
	assert.Nil(t, row.UsedAt)
	assert.Nil(t, row.RevokedAt)
	assert.Len(t, f.rows(t), 2)
}

// TestRefreshAccountState 检查登录之后账号被停用、被删掉，再续期：ACCOUNT_DISABLED，这一行的 used_at 还是空。
func TestRefreshAccountState(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken

	f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", accountbiz.StatusDisabled, zhang.ID)
	got := failed(t, f.refresh(r1), "invalid_grant", "ACCOUNT_DISABLED")
	assert.Equal(t, "账号已停用", got.ErrorDescription)
	row := f.row(t, r1)
	assert.Nil(t, row.UsedAt, "nothing is changed")
	assert.Nil(t, row.RevokedAt)
	assert.Len(t, f.rows(t), 1)

	// 重新启用以后同一张还能用：前面那次什么都没改
	f.exec(t, "UPDATE tenant_account SET status = ? WHERE account_id = ?", accountbiz.StatusEnabled, zhang.ID)
	r2 := tokens(t, f.refresh(r1)).RefreshToken

	// 账号删了：找不到，也是 ACCOUNT_DISABLED
	f.deleteAccount(t, zhang.ID)
	failed(t, f.refresh(r2), "invalid_grant", "ACCOUNT_DISABLED")
	row = f.row(t, r2)
	assert.Nil(t, row.UsedAt)
	assert.Nil(t, row.RevokedAt)
}

// TestRefreshTenantState 检查登录之后租户被停用：TENANT_DISABLED；租户到期：TENANT_EXPIRED；租户没了当成停用。
// 每一次这一行的 used_at 都还是空。
func TestRefreshTenantState(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken
	// refuse 拿 R1 续期，要被拒绝、错误码是 wantCode，而且什么都没改
	refuse := func(wantCode string) failure {
		t.Helper()
		got := failed(t, f.refresh(r1), "invalid_grant", wantCode)
		row := f.row(t, r1)
		assert.Nil(t, row.UsedAt, wantCode)
		assert.Nil(t, row.RevokedAt, wantCode)
		return got
	}

	f.exec(t, "UPDATE tenant SET status = ? WHERE tenant_id = ?", tenantsbiz.StatusDisabled, tenantID)
	assert.Equal(t, "租户已停用", refuse("TENANT_DISABLED").ErrorDescription)

	// 启用回来，到期时间正好是现在
	f.exec(t, "UPDATE tenant SET status = ?, expires_at = ? WHERE tenant_id = ?", tenantsbiz.StatusEnabled, f.clock.Now(), tenantID)
	assert.Equal(t, "租户已到期", refuse("TENANT_EXPIRED").ErrorDescription)

	// 恢复成不到期以后同一张还能用：前面几次什么都没改
	f.exec(t, "UPDATE tenant SET expires_at = NULL WHERE tenant_id = ?", tenantID)
	r2 := tokens(t, f.refresh(r1)).RefreshToken

	// 租户这一行没了：找不到，当成停用
	f.exec(t, "DELETE FROM tenant WHERE tenant_id = ?", tenantID)
	failed(t, f.refresh(r2), "invalid_grant", "TENANT_DISABLED")
	assert.Nil(t, f.row(t, r2).UsedAt)
	assert.Nil(t, f.row(t, r2).RevokedAt)
	assert.Len(t, f.rows(t), 2)
}

// TestRefreshLoginNameChanged 检查登录之后账号的登录名在库里被改了：续期拿到的 access token 里是新的登录名。
func TestRefreshLoginNameChanged(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	zhang := f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	first := tokens(t, f.login(gsCode, zhangMobile, zhangPassword))
	assert.Equal(t, zhangMobile, f.claims(t, first).LoginName)

	f.exec(t, "UPDATE tenant_account SET login_name = ? WHERE account_id = ?", "13900000000", zhang.ID)
	claims := f.claims(t, tokens(t, f.refresh(first.RefreshToken)))
	assert.Equal(t, "13900000000", claims.LoginName)
	assert.Equal(t, zhang.ID, claims.AccountID)
}

// TestRefreshConcurrent 检查两个 goroutine 同时拿同一张没用过的续期（如开着两个标签页）：都成功，各拿一对新的，
// 两对之后都能再续。
func TestRefreshConcurrent(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken

	recs := make([]*httptest.ResponseRecorder, 2)
	gate := make(chan struct{})
	var wg sync.WaitGroup
	for i := range recs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate // 一起放行
			recs[i] = f.refresh(r1)
		}()
	}
	close(gate)
	wg.Wait()

	assert.Len(t, f.rows(t), 3, "R1 and the two new tokens")
	f.clock.Advance(time.Hour)
	for _, rec := range recs {
		tokens(t, f.refresh(tokens(t, rec).RefreshToken))
	}
	assert.Empty(t, f.log.String())
}

// TestRevoke 检查拿没用过的 refresh token 退出：200，没有内容；这条链都作废了；之后续不了期；另一条链不受影响。
func TestRevoke(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken
	other := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken

	f.clock.Advance(time.Minute)
	revokedAt := f.clock.Now()
	checkRevoked(t, f.revoke(r1))

	row := f.row(t, r1)
	require.NotNil(t, row.RevokedAt)
	assert.True(t, row.RevokedAt.Equal(revokedAt), "revoked_at is %s, want %s", row.RevokedAt, revokedAt)
	assert.Nil(t, row.UsedAt)

	failed(t, f.refresh(r1), "invalid_grant", "REFRESH_TOKEN_INVALID")

	row = f.row(t, other)
	assert.Nil(t, row.RevokedAt, "the other chain is not touched")
	tokens(t, f.refresh(other))
}

// TestRevokeUsedToken 检查拿用过的退出（R1 已经换成了 R2）：R2 也被作废，之后 R2 续不了期。
func TestRevokeUsedToken(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken
	r2 := tokens(t, f.refresh(r1)).RefreshToken

	checkRevoked(t, f.revoke(r1))

	for _, plain := range []string{r1, r2} {
		row := f.row(t, plain)
		require.NotNil(t, row.RevokedAt, "both rows of the chain are revoked")
	}
	failed(t, f.refresh(r2), "invalid_grant", "REFRESH_TOKEN_INVALID")
}

// TestRevokeUnknownOrDeadToken 检查拿乱写的、已经作废的、已经过期的退出：都是 200，库里没有变化。
func TestRevokeUnknownOrDeadToken(t *testing.T) {
	f := newFixture(t)
	tenantID := f.addTenant(t, gsCode)
	f.addAccount(t, tenantID, zhangMobile, zhangPassword)
	r1 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken

	// 乱写的
	checkRevoked(t, f.revoke("not-a-refresh-token"))
	row := f.row(t, r1)
	assert.Nil(t, row.RevokedAt)

	// 已经作废的再退出一次：作废的时间还是第一次那个
	f.clock.Advance(time.Minute)
	firstAt := f.clock.Now()
	checkRevoked(t, f.revoke(r1))
	f.clock.Advance(time.Minute)
	checkRevoked(t, f.revoke(r1))
	row = f.row(t, r1)
	require.NotNil(t, row.RevokedAt)
	assert.True(t, row.RevokedAt.Equal(firstAt), "revoked_at is %s, want %s", row.RevokedAt, firstAt)

	// 已经过期的：不动它
	r2 := tokens(t, f.login(gsCode, zhangMobile, zhangPassword)).RefreshToken
	f.clock.Advance(refreshTTL)
	checkRevoked(t, f.revoke(r2))
	row = f.row(t, r2)
	assert.Nil(t, row.RevokedAt)
	assert.Len(t, f.rows(t), 2)
}

// TestRevokeBadRequest 检查退出时没传 token、表单解析不了：400、invalid_request。写在地址的问号后面不算。不连库。
func TestRevokeBadRequest(t *testing.T) {
	router := newRouter(t, idbtest.MemoryMiddleware(t), service.NewTokenService(biz.NewTokenUsecase(nil, nil, refreshTTL, nil), nil, nil))
	malformed := httptest.NewRequest(http.MethodPost, revokePath, strings.NewReader("token=%zz"))
	malformed.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	for _, tt := range []struct {
		name string
		req  *http.Request
	}{
		{"no token", formRequest(revokePath, url.Values{})},
		{"empty token", formRequest(revokePath, url.Values{"token": {""}})},
		{"token in the query string", formRequest(revokePath+"?token=not-a-refresh-token", url.Values{})},
		{"malformed form", malformed},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got := failed(t, serve(router, tt.req), "invalid_request", "VALIDATION_FAILED")
			assert.Equal(t, "参数缺失或不对", got.ErrorDescription)
		})
	}
}

// errBroken 是 brokenTenants 返回的错。
var errBroken = errors.New("tenant storage exploded")

// brokenTenants 是一找就出错的 service.Tenants，假装库连不上。
type brokenTenants struct{}

func (brokenTenants) GetTenantByCode(context.Context, string) (*tenantsbiz.Tenant, error) {
	return nil, errBroken
}

func (brokenTenants) GetTenant(context.Context, uint64) (*tenantsbiz.Tenant, error) {
	return nil, errBroken
}

// TestInternalError 检查程序自己出错（对照表以外的错）：500，这时是 problem+json 的形状，响应里不带内部的错，
// 照样带着不让缓存的两个头。不连库。
func TestInternalError(t *testing.T) {
	router := newRouter(t, idbtest.MemoryMiddleware(t), service.NewTokenService(biz.NewTokenUsecase(nil, nil, refreshTTL, nil), nil, brokenTenants{}))
	rec := serve(router, formRequest(tokenPath, passwordForm(gsCode, zhangMobile, zhangPassword)))
	require.Equal(t, http.StatusInternalServerError, rec.Code, rec.Body.String())
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	assert.NotContains(t, rec.Body.String(), errBroken.Error())
	checkNoStore(t, rec)
}
