// Package oauth 是登录模块：登录、续期、退出、鉴权，管公共库的表 tenant_refresh_token。
//
//   - POST /oauth/token：用租户编号、登录名、密码登录，或者用 refresh token 续期，拿到一对 token。
//     access token 是签名的 JWT，里面带着账号和租户，验它不用查 refresh token；refresh token 是随机字符串，库里只存哈希。
//   - POST /oauth/revoke：退出，作废这次登录的 refresh token。已经发出的 access token 还能用到它过期。
//
// 每次登录开一条链，续期把旧的 refresh token 换成同一条链上的新的。旧的用掉后 10 秒内还能再换（biz.ReuseGrace）：
// 两个标签页同时续期、网络不好自动重试都会这样。过了 10 秒又被拿来用时当成被偷了，整条链作废，并在日志通道 oauth 里记一条警告。
//
// # 鉴权
//
// 别的模块的接口要登录后才能用时，挂上 RequireLogin 返回的中间件：Requires 写上 oauth，Boot 里取中间件，
// Routes 里先 r.Use，再注册路由。它只管这个模块自己的路由分组，每个模块都要自己挂：
//
//	var (
//		h            *entry.HTTP
//		requireLogin func(http.Handler) http.Handler
//	)
//	return app.Module{
//		Name:     "goods",
//		Requires: []string{"oauth"}, // main.go 里 oauth 要注册在前面
//		Boot: func(_ context.Context, a *app.App) (err error) {
//			// 组装 h
//			requireLogin, err = oauth.RequireLogin(a)
//			return err
//		},
//		Routes: func(r chi.Router, a *app.App) {
//			r.Use(requireLogin)
//			// 如需访问业务库，在这里挂 r.Use(idb.BusinessMiddleware(a.DB, business))。
//			h.Routes(r)
//		},
//	}
//
// 过了中间件，ctx 里就有当前租户（idb 按它选库，mtenant.ID 取）和账号（mhttpx.AccountFromContext 取）。
// 租户只从 token 来，请求头里写什么都不算。没过的响应 401 或 403，见 entry.RequireLogin。
//
// 每个请求都查一次租户和账号，所以停用以后下一次请求就进不来；不查退没退出，退出后 access token 还能用到它过期。
// 只管有没有登录，不管角色和权限。
//
// # 作废账号的登录
//
// 别的模块停用、删除账号时，在同一个事务里调 biz.SessionUsecase.RevokeAccount，作废这个账号的全部 refresh token：
// 账号重新启用后，旧的登录不会复活。
//
// # 依赖和配置
//
// 登录、鉴权要找账号、看租户能不能用，所以依赖 account 和 tenants 模块。
// 配置段 oauth（config/config.yaml）：signing_secret 是 access token 的签名密钥，
// access_ttl、refresh_ttl 是 access token、refresh token 多久过期，
// max_concurrent_auth、max_concurrent_refresh 分别限制同时鉴权、续期的请求数，见 Config。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 和 RequireLogin 里按 data → biz → service 组装。
package oauth

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/account"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants"
)

// moduleName 是模块名，也是配置段和日志通道的名字。
const moduleName = "oauth"

// minSigningSecretBytes 是签名密钥最少几个字节：access token 用 HS256 签名，密钥至少要 32 个字节。
const minSigningSecretBytes = 32

// exampleSigningSecret 是 .env.example 里给开发用的签名密钥，那边改了这里跟着改。
// 它写在仓库里，谁都能拿它签出别人的 access token，所以 app.env 是 prod 时不许用。
const exampleSigningSecret = "drugox-dev-only-signing-secret-change-me-in-production"

// errExampleSecret 表示 app.env 是 prod，签名密钥还是 .env.example 里那个。
var errExampleSecret = errors.New("oauth.signing_secret: the development secret from .env.example must not be used in prod, " +
	"set OAUTH_SIGNING_SECRET to your own random secret, e.g. the output of openssl rand -base64 48")

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Config 是配置段 oauth。密钥和两项有效期必填。
type Config struct {
	// MaxConcurrentAuth 是每个鉴权中间件同时核验身份的上限，0 不限制。
	MaxConcurrentAuth int `mapstructure:"max_concurrent_auth"`
	// MaxConcurrentRefresh 是本进程同时执行的续期操作上限，0 不限制。
	MaxConcurrentRefresh int `mapstructure:"max_concurrent_refresh"`
	// SigningSecret 是 access token 的签名密钥，至少 32 个字节。换掉它，已经发出的 access token 都失效。
	SigningSecret string `mapstructure:"signing_secret"`
	// AccessTTL 是 access token 多久过期，大于 0，如 1h。
	AccessTTL time.Duration `mapstructure:"access_ttl"`
	// RefreshTTL 是 refresh token 多久过期，大于 0，如 720h。
	RefreshTTL time.Duration `mapstructure:"refresh_ttl"`
}

// Validate 检查配置，有问题的项一次都列出来，每条以配置的路径开头。
// 错误里只说密钥有几个字节，不带密钥的值。
func (c Config) Validate() error {
	var errs []error
	if c.MaxConcurrentAuth < 0 {
		errs = append(errs, errors.New("oauth.max_concurrent_auth: must not be negative"))
	}
	if c.MaxConcurrentRefresh < 0 {
		errs = append(errs, errors.New("oauth.max_concurrent_refresh: must not be negative"))
	}
	if n := len(c.SigningSecret); n < minSigningSecretBytes {
		errs = append(errs, fmt.Errorf("oauth.signing_secret: must be at least %d bytes, got %d", minSigningSecretBytes, n))
	}
	if c.AccessTTL <= 0 {
		errs = append(errs, fmt.Errorf("oauth.access_ttl: must be positive, got %s", c.AccessTTL))
	}
	if c.RefreshTTL <= 0 {
		errs = append(errs, fmt.Errorf("oauth.refresh_ttl: must be positive, got %s", c.RefreshTTL))
	}
	return errors.Join(errs...)
}

// Module 返回 oauth 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.TokenService
	return app.Module{
		Name:         moduleName,
		Requires:     []string{"account", "tenants"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, err := loadConfig(a)
			return err
		},
		Boot: func(_ context.Context, a *app.App) error {
			d, err := newDeps(a)
			if err != nil {
				return err
			}

			repo := data.NewRefreshTokenRepo()
			uc := biz.NewTokenUsecase(repo, d.signer, d.cfg.RefreshTTL, a.Log.Channel(moduleName))
			svc = service.NewTokenService(uc, d.accounts, d.tenants, service.WithRefreshLimit(d.cfg.MaxConcurrentRefresh))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			entry.NewHTTP(svc).Routes(r)
		},
	}
}

// RequireLogin 返回要求登录的中间件，别的模块在自己的 Boot 里取、在 Routes 里挂，写法见包文档；
// 它做什么、没过时响应什么见 entry.RequireLogin。配置段 oauth 不合格、没配数据库时返回错误。
func RequireLogin(a *app.App) (func(http.Handler) http.Handler, error) {
	d, err := newDeps(a)
	if err != nil {
		return nil, err
	}
	svc := service.NewAuthService(biz.NewAuthUsecase(d.signer), d.accounts, d.tenants, service.WithAuthLimit(d.cfg.MaxConcurrentAuth))
	return entry.RequireLogin(svc), nil
}

// deps 是登录（Module 的 Boot）和鉴权（RequireLogin）都要用的东西，用 newDeps 准备。
type deps struct {
	cfg      Config
	signer   *iauth.TokenSigner
	accounts service.Accounts
	tenants  service.Tenants
}

// newDeps 读配置，建签名器，取找账号、找租户的业务规则：用 account、tenants 模块的，不直接查它们的表。
// 先检查配置，再看有没有数据库，哪一样不行就返回错误。
func newDeps(a *app.App) (*deps, error) {
	cfg, err := loadConfig(a)
	if err != nil {
		return nil, err
	}
	signer, err := iauth.NewTokenSigner([]byte(cfg.SigningSecret), cfg.AccessTTL)
	if err != nil {
		return nil, err
	}
	accounts, err := account.NewUsecase(a)
	if err != nil {
		return nil, err
	}
	tenantUC, err := tenants.NewUsecase(a)
	if err != nil {
		return nil, err
	}
	return &deps{cfg: cfg, signer: signer, accounts: accounts, tenants: tenantUC}, nil
}

// loadConfig 读配置段 oauth 并检查：三项都要合格（见 Config.Validate），
// app.env 是 prod 时签名密钥不能还是 .env.example 里那个。返回的错误里不带密钥的值。
func loadConfig(a *app.App) (Config, error) {
	var cfg Config
	if err := a.Config.Decode(moduleName, &cfg); err != nil {
		return Config{}, err
	}
	if err := cfg.Validate(); err != nil {
		return Config{}, err
	}
	if a.Env == app.EnvProd && cfg.SigningSecret == exampleSigningSecret {
		return Config{}, errExampleSecret
	}
	return cfg, nil
}
