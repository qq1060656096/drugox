package biz

import (
	"context"
	"errors"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/qq1060656096/drugox/mtenant"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/icontact"
	accountbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account/biz"
	tenantsbiz "github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// IssueTokenParams.GrantType 认识的两个值。
const (
	// GrantPassword 是用密码登录。
	GrantPassword = "password"
	// GrantRefreshToken 是用 refresh token 续期。
	GrantRefreshToken = "refresh_token"
)

// ReuseGrace 是 refresh token 第一次用掉以后，多久之内还能再拿来续期，从第一次用掉的时候算，再用不会往后延。
//
// 开着两个标签页同时续期，或者响应丢了自动重试，都会把同一张拿来用两次，这不是被偷了。
// 代价是偷到的人在这段时间里拿来用也发现不了，所以不要调长。
const ReuseGrace = 10 * time.Second

var (
	// ErrNotFound 表示没有这张 refresh token，RefreshTokenRepo 的实现按哈希找不到时返回它。
	ErrNotFound = errors.New("oauth: refresh token not found")
	// ErrStale 表示这张 refresh token 换不了新的：作废了，或者用过而且过了宽限期，RefreshTokenRepo.Rotate 返回它。
	ErrStale = errors.New("oauth: refresh token already used or revoked")
)

// 登录、续期不成的几种情况，TokenUsecase 返回它们，入口按它们给调用方不同的错误码；账号、租户不能用的那三个 AuthUsecase 也返回。
// 少了必填的项不在这里，返回的是 *mvalid.Error。
var (
	// ErrUnsupportedGrantType 表示 grant_type 不认识。
	ErrUnsupportedGrantType = errors.New("oauth: unsupported grant type")
	// ErrInvalidCredentials 表示登录名或密码不对：租户编号不存在、这家的内部账号里没有这个登录名、账号没有密码、密码不对，
	// 都是它，不说是哪一种。
	ErrInvalidCredentials = errors.New("oauth: invalid credentials")
	// ErrAccountDisabled 表示账号停用了；续期时账号找不到（包括已经删了）也是它。
	ErrAccountDisabled = errors.New("oauth: account disabled")
	// ErrTenantDisabled 表示租户停用了；续期时租户找不到也是它。
	ErrTenantDisabled = errors.New("oauth: tenant disabled")
	// ErrTenantExpired 表示租户到期了。
	ErrTenantExpired = errors.New("oauth: tenant expired")
	// ErrRefreshTokenInvalid 表示这张 refresh token 不能用了：不认识、过期了、作废了，或者用过而且过了 ReuseGrace。
	ErrRefreshTokenInvalid = errors.New("oauth: refresh token invalid")
)

// RefreshToken 是一张 refresh token。里面没有它的原文，只有哈希。新的用 NewRefreshToken 造。
//
// 一次登录是一条链：登录时开一条，在这条链上续期换出来的 refresh token 都带同一个 ChainID。
type RefreshToken struct {
	// ID 是 refresh token 的 ID，保存时由 RefreshTokenRepo 填上。
	ID uint64
	// TokenHash 是原文的哈希，见 iauth.HashRefreshToken。
	TokenHash string
	// TenantID 是租户 ID。
	TenantID uint64
	// AccountID 是账号 ID。
	AccountID uint64
	// ChainID 是属于哪条链，ULID 的 26 个字符。
	ChainID string
	// ExpiresAt 是过期时间。
	ExpiresAt time.Time
	// UsedAt 是第一次拿去续期用掉的时间，nil 表示还没用；在 ReuseGrace 里再用不改它。
	UsedAt *time.Time
	// RevokedAt 是作废的时间，nil 表示没作废。
	RevokedAt *time.Time
	// CreatedAt 是发出的时间。
	CreatedAt time.Time
}

// NewRefreshToken 给账号 a 在链 chainID 上造一张新的 refresh token：now 发出，过了 ttl 过期。
// plain 是它的原文，只能交给调用方一次，不能存、不能打日志。返回的 RefreshToken 还没有 ID，由 RefreshTokenRepo 保存时填上。
func NewRefreshToken(a *accountbiz.Account, chainID string, now time.Time, ttl time.Duration) (t *RefreshToken, plain string) {
	plain, hash := iauth.NewRefreshToken()
	return &RefreshToken{
		TokenHash: hash,
		TenantID:  a.TenantID,
		AccountID: a.ID,
		ChainID:   chainID,
		ExpiresAt: now.Add(ttl),
		CreatedAt: now,
	}, plain
}

// RefreshTokenRepo 是 refresh token 的存取接口（接口定义在使用方），data 包实现它。
// 时间都由调用方给，实现不取当前时间。
type RefreshTokenRepo interface {
	// Save 保存新的 refresh token t，返回填上 ID 的整条记录，不修改 t。
	Save(ctx context.Context, t *RefreshToken) (*RefreshToken, error)
	// FindByHash 按哈希找，用过的、作废的、过期的也返回；找不到返回 ErrNotFound。
	FindByHash(ctx context.Context, hash string) (*RefreshToken, error)
	// Rotate 在一个事务里用掉 oldID 这张，并保存 next，返回 next 填上 ID 的整条记录，不修改 next。
	// 没用过的标成在 now 用过；用过还不到 grace 的也能换，原来的 UsedAt 不改。
	// 作废了的、用过已经到 grace 的、没有这一张的，什么都不存，返回 ErrStale。
	Rotate(ctx context.Context, oldID uint64, now time.Time, grace time.Duration, next *RefreshToken) (*RefreshToken, error)
	// RevokeChain 把链 chainID 上还没作废的都标成在 now 作废，用过的、没用过的一起。
	// 正好有别的请求在这条链上续期时，它换出来的那张也要作废，返回以后这条链上没有能用的。
	RevokeChain(ctx context.Context, chainID string, now time.Time) error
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

// IssueTokenParams 是 TokenUsecase.PrepareToken 的参数。json 标签名是校验错误里的字段名，和表单里的一样。
type IssueTokenParams struct {
	// GrantType 是哪一种：GrantPassword 或 GrantRefreshToken，必填。
	GrantType string `json:"grant_type" validate:"required"`
	// TenantCode 是租户编号，登录时必填，不分大小写，首尾的空白不算。
	TenantCode string `json:"tenant_code" validate:"required_if=GrantType password"`
	// Username 是登录名，登录时必填。是手机号时可以带空格、横线、+86，见 normalizeUsername。
	Username string `json:"username" validate:"required_if=GrantType password"`
	// Password 是密码，登录时必填，原样使用，不去空白。
	Password string `json:"password" validate:"required_if=GrantType password"`
	// RefreshToken 是 refresh token 的原文，续期时必填。
	RefreshToken string `json:"refresh_token" validate:"required_if=GrantType refresh_token"`
}

// RevokeParams 是 TokenUsecase.Revoke 的参数。
type RevokeParams struct {
	// Token 是要退出的那次登录的 refresh token 的原文，必填；这条链上的哪一张都行，用过的也行。
	Token string `json:"token" validate:"required"`
}

// TokenPair 是发给调用方的一对 token。
type TokenPair struct {
	// AccessToken 是 access token。
	AccessToken string
	// ExpiresIn 是 access token 还有多少秒过期。
	ExpiresIn int
	// RefreshToken 是 refresh token 的原文，只在这里交出去一次，库里只存它的哈希。
	RefreshToken string
}

// TokenUsecase 是登录的业务规则：登录和续期（PrepareToken、IssueToken）、退出（Revoke）。
// 建好以后不再改动，可以同时给多个请求用。
type TokenUsecase struct {
	repo       RefreshTokenRepo
	accounts   Accounts
	tenants    Tenants
	signer     *iauth.TokenSigner
	refreshTTL time.Duration
	log        *slog.Logger
	clock      func() time.Time
}

// Option 是 NewTokenUsecase 的可选项。
type Option func(*TokenUsecase)

// WithClock 换掉取当前时间的时钟，测试用它拨时间；不给时用 time.Now。
func WithClock(now func() time.Time) Option {
	return func(uc *TokenUsecase) { uc.clock = now }
}

// NewTokenUsecase 创建 TokenUsecase：refresh token 存在 repo 里，账号、租户从 accounts、tenants 找，
// access token 用 signer 签，refresh token 发出后 refreshTTL 过期。
// log 记录用过的 refresh token 又被拿来用，为 nil 时用 slog.Default()。
func NewTokenUsecase(repo RefreshTokenRepo, accounts Accounts, tenants Tenants,
	signer *iauth.TokenSigner, refreshTTL time.Duration, log *slog.Logger, opts ...Option) *TokenUsecase {
	if log == nil {
		log = slog.Default()
	}
	uc := &TokenUsecase{
		repo:       repo,
		accounts:   accounts,
		tenants:    tenants,
		signer:     signer,
		refreshTTL: refreshTTL,
		log:        log,
		clock:      time.Now,
	}
	for _, opt := range opts {
		opt(uc)
	}
	// 先把假哈希算好：不然第一个找不到账号的登录要多等一次算哈希的时间。算不出来的错误等登录用到时再报
	_, _ = dummyPasswordHash()
	return uc
}

// now 返回时钟给的当前时间，换成 UTC、截到微秒：和表里时间列的精度一致，存进去的和之后读出来的相同。
func (uc *TokenUsecase) now() time.Time {
	return uc.clock().UTC().Truncate(time.Microsecond)
}

// dummyPassword 是算假哈希用的密码。
const dummyPassword = "drugox dummy password"

// dummyPasswordHash 返回一个固定的假哈希：登录时租户或账号找不到、账号没有密码，也拿它验一次密码，
// 让这几种情况和密码不对花的时间差不多，从响应的快慢试不出哪些租户、哪些账号存在。
// bcrypt 慢，整个进程只算一次。
var dummyPasswordHash = sync.OnceValues(func() (string, error) {
	return iauth.HashPassword(dummyPassword)
})

// TokenIssue 保存已校验的发放请求。新的凭证只有写入成功后才交给调用方。
type TokenIssue struct {
	old  *RefreshToken
	next *RefreshToken
	pair *TokenPair
}

// IsRotation 报告本次发放是否需要同时用掉旧凭证。
func (issue *TokenIssue) IsRotation() bool { return issue.old != nil }

// PrepareToken 校验登录或续期请求并生成凭证。密码校验和重放时作废整条链都在轮换事务前完成。
// 按 p.GrantType 分两种：GrantPassword 是用密码登录，见 passwordLogin；
// GrantRefreshToken 是续期，见 refresh。少了这一种必填的项返回 *mvalid.Error，别的值返回 ErrUnsupportedGrantType。
func (uc *TokenUsecase) PrepareToken(ctx context.Context, p IssueTokenParams) (*TokenIssue, error) {
	p.TenantCode = strings.TrimSpace(p.TenantCode)
	p.Username = normalizeUsername(p.Username)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	switch p.GrantType {
	case GrantPassword:
		return uc.passwordLogin(ctx, p.TenantCode, p.Username, p.Password)
	case GrantRefreshToken:
		return uc.refresh(ctx, p.RefreshToken)
	}
	return nil, ErrUnsupportedGrantType
}

// passwordLogin 验证租户编号、登录名和密码，成功后生成一对新链上的 token。只在内部账号里找人。按顺序判断：
//
//  1. 租户编号不存在、这家的内部账号里没有这个登录名、账号没有密码、密码不对：返回 ErrInvalidCredentials；
//  2. 密码对，账号停用：返回 ErrAccountDisabled；
//  3. 密码对，租户停用：返回 ErrTenantDisabled；
//  4. 密码对，租户到期：返回 ErrTenantExpired。
//
// 一定是先验密码，再看状态：密码不对的时候不说账号、租户停没停用，免得被人试出哪些账号存在。
func (uc *TokenUsecase) passwordLogin(ctx context.Context, tenantCode, username, password string) (*TokenIssue, error) {
	now := uc.now()
	tenant, account, err := uc.findForLogin(ctx, tenantCode, username)
	if err != nil {
		return nil, err
	}

	// 不管找没找到账号都验一次密码：找不到、没有密码时拿假哈希验，结果不用
	hash, err := dummyPasswordHash()
	if err != nil {
		return nil, err
	}
	hasPassword := account != nil && account.PasswordHash != ""
	if hasPassword {
		hash = account.PasswordHash
	}
	if matched := iauth.CheckPassword(hash, password); !hasPassword || !matched {
		return nil, ErrInvalidCredentials
	}

	if account.Status == accountbiz.StatusDisabled {
		return nil, ErrAccountDisabled
	}
	if err := tenantUsable(tenant, now); err != nil {
		return nil, err
	}

	next, pair := uc.issue(tenant, account, ulid.Make().String(), now) // 每次登录新开一条链
	return &TokenIssue{next: next, pair: pair}, nil
}

// refresh 校验 refresh token，准备在同一条链上续期。按顺序判断：
//
//  1. 找不到这一张、过期了、已经作废：什么都不改，返回 ErrRefreshTokenInvalid；
//  2. 用过，而且过了 ReuseGrace：当成被偷了，记一条警告日志，作废整条链，返回 ErrRefreshTokenInvalid；
//  3. 账号找不到（包括已经删了）、账号停用：什么都不改，返回 ErrAccountDisabled；
//  4. 租户找不到、租户停用：什么都不改，返回 ErrTenantDisabled；
//  5. 租户到期：什么都不改，返回 ErrTenantExpired；
//  6. 都正常：生成一对新的。用过还不到 ReuseGrace 的也在这里，前面发的那对照样能用。
//
// 新的 refresh token 重新算有效期，不沿用旧的过期时间；新的 access token 里是账号和租户现在的情况，
// 比如登录之后登录名改了，续期拿到的是新的登录名。
func (uc *TokenUsecase) refresh(ctx context.Context, plain string) (*TokenIssue, error) {
	now := uc.now()
	old, err := uc.repo.FindByHash(ctx, iauth.HashRefreshToken(plain))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrRefreshTokenInvalid
	}
	if err != nil {
		return nil, err
	}
	if !old.ExpiresAt.After(now) || old.RevokedAt != nil {
		return nil, ErrRefreshTokenInvalid
	}
	if old.UsedAt != nil && !old.UsedAt.Add(ReuseGrace).After(now) {
		// 不带 token 和它的哈希：看日志的人不该拿到能查出 token 的东西
		uc.log.WarnContext(ctx, "used refresh token presented again, revoking its chain",
			mtenant.Key, tenantKey(old.TenantID), "account_id", old.AccountID, "chain_id", old.ChainID)
		if err := uc.repo.RevokeChain(ctx, old.ChainID, now); err != nil {
			return nil, err
		}
		return nil, ErrRefreshTokenInvalid
	}

	account, err := uc.accounts.GetAccount(withTenant(ctx, old.TenantID), old.AccountID)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return nil, ErrAccountDisabled
	}
	if err != nil {
		return nil, err
	}
	if account.Status == accountbiz.StatusDisabled {
		return nil, ErrAccountDisabled
	}
	tenant, err := uc.tenants.GetTenant(ctx, old.TenantID)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, ErrTenantDisabled
	}
	if err != nil {
		return nil, err
	}
	if err := tenantUsable(tenant, now); err != nil {
		return nil, err
	}

	next, pair := uc.issue(tenant, account, old.ChainID, now)
	return &TokenIssue{old: old, next: next, pair: pair}, nil
}

// IssueToken 保存新凭证。续期时旧凭证的使用标记和新凭证必须一起写入。
// 如果这条链在校验后、写入前被作废，返回 ErrRefreshTokenInvalid。
func (uc *TokenUsecase) IssueToken(ctx context.Context, issue *TokenIssue) (*TokenPair, error) {
	if !issue.IsRotation() {
		if _, err := uc.repo.Save(ctx, issue.next); err != nil {
			return nil, err
		}
	} else {
		_, err := uc.repo.Rotate(ctx, issue.old.ID, issue.next.CreatedAt, ReuseGrace, issue.next)
		if errors.Is(err, ErrStale) {
			return nil, ErrRefreshTokenInvalid
		}
		if err != nil {
			return nil, err
		}
	}
	return issue.pair, nil
}

// Revoke 退出一次登录：p.Token 是这次登录的 refresh token，用没用过都行，把它那条链作废。
// 没传返回 *mvalid.Error。不认识、过期了、已经作废的什么都不做，也算成功：不说这张 token 认不认识。
//
// 只作废 refresh token：已经发出的 access token 不查表，退出后还能用到它过期。
func (uc *TokenUsecase) Revoke(ctx context.Context, p RevokeParams) error {
	if err := mvalid.Validate(ctx, p); err != nil {
		return err
	}
	now := uc.now()
	t, err := uc.repo.FindByHash(ctx, iauth.HashRefreshToken(p.Token))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if !t.ExpiresAt.After(now) || t.RevokedAt != nil {
		return nil
	}
	return uc.repo.RevokeChain(ctx, t.ChainID, now)
}

// findForLogin 找登录用的租户和账号。租户编号不存在时两个都是 nil；这家的内部账号里没有这个登录名时账号是 nil。
// 这两种都不算错，由 passwordLogin 验过密码以后再一起拒绝。
func (uc *TokenUsecase) findForLogin(ctx context.Context, tenantCode, username string) (*tenantsbiz.Tenant, *accountbiz.Account, error) {
	tenant, err := uc.tenants.GetTenantByCode(ctx, tenantCode)
	if errors.Is(err, tenantsbiz.ErrNotFound) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	account, err := uc.accounts.FindForLogin(withTenant(ctx, tenant.ID), username)
	if errors.Is(err, accountbiz.ErrNotFound) {
		return tenant, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	return tenant, account, nil
}

// issue 给租户 t 的账号 a 在链 chainID 上发一对新的 token，登录和续期共用。
// 返回的 RefreshToken 是要存进库的，这里不存，由调用方存；TokenPair 是交给调用方的。
// access token 里的内容按账号和租户现在的情况填。
func (uc *TokenUsecase) issue(t *tenantsbiz.Tenant, a *accountbiz.Account, chainID string, now time.Time) (*RefreshToken, *TokenPair) {
	access, expiresIn := uc.signer.Sign(iauth.Claims{
		AccountID:         a.ID,
		LoginName:         a.LoginName,
		AccountType:       a.Type,
		AccountCode:       a.Code,
		TenantID:          t.ID,
		TenantCode:        t.Code,
		CredentialVersion: a.CredentialVersion,
		ChainID:           chainID,
	}, now)
	next, plain := NewRefreshToken(a, chainID, now, uc.refreshTTL)
	return next, &TokenPair{AccessToken: access, ExpiresIn: expiresIn, RefreshToken: plain}
}

// normalizeUsername 整理表单里的登录名：是手机号时整理成库里存的样子（见 icontact.Normalize），
// 如 +86 138-0000-0000 变成 13800000000；不是手机号的只去掉首尾空白。
func normalizeUsername(username string) string {
	if mobile, err := icontact.Normalize(icontact.Mobile, username); err == nil {
		return mobile
	}
	return strings.TrimSpace(username)
}

// tenantUsable 判断租户 t 在 now 这个时刻能不能用，把 tenants 模块的错误换成本模块的：
// 停用返回 ErrTenantDisabled，到期返回 ErrTenantExpired，能用返回 nil。
func tenantUsable(t *tenantsbiz.Tenant, now time.Time) error {
	err := t.Usable(now)
	switch {
	case errors.Is(err, tenantsbiz.ErrDisabled):
		return ErrTenantDisabled
	case errors.Is(err, tenantsbiz.ErrExpired):
		return ErrTenantExpired
	}
	return err
}

// withTenant 把租户 tenantID 放进 ctx：account 模块从 ctx 里取租户，登录、续期的请求不带租户，是本模块查出来的。
// ctx 里原来带着别的租户时换成这一个。
func withTenant(ctx context.Context, tenantID uint64) context.Context {
	return mtenant.WithID(ctx, tenantKey(tenantID))
}

// tenantKey 返回租户 ID 在 ctx 和日志里的写法：十进制的字符串。
func tenantKey(tenantID uint64) string { return strconv.FormatUint(tenantID, 10) }
