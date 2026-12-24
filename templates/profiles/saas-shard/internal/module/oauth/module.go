// Package oauth 是登录模块：登录、续期、退出，管公共库的表 tenant_refresh_token。
//
//   - POST /oauth/token：用租户编号、登录名、密码登录，或者用 refresh token 续期，拿到一对 token。
//     access token 是签名的 JWT，里面带着账号和租户，验它不用查 refresh token；refresh token 是随机字符串，库里只存哈希。
//   - POST /oauth/revoke：退出，作废这次登录的 refresh token。已经发出的 access token 还能用到它过期。
//
// 每次登录开一条链，续期把旧的 refresh token 换成同一条链上的新的；旧的又被拿来用时当成被偷了，整条链作废，
// 并在日志通道 oauth 里记一条警告。
//
// 登录时要找账号、看租户能不能用，所以依赖 account 和 tenants 模块。
// 配置段 oauth（config/config.yaml）：signing_secret 是 access token 的签名密钥，
// access_ttl、refresh_ttl 是 access token、refresh token 多久过期，见 Config。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。在 Boot 里按 data → biz → service 组装。
package oauth

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/iauth"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/account"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/oauth/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/tenants"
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

// Config 是配置段 oauth。三项都要配，没有默认值。
type Config struct {
	// SigningSecret 是 access token 的签名密钥，至少 32 个字节。换掉它，已经发出的 access token 都失效。
	SigningSecret string `mapstructure:"signing_secret"`
	// AccessTTL 是 access token 多久过期，大于 0，如 1h。
	AccessTTL time.Duration `mapstructure:"access_ttl"`
	// RefreshTTL 是 refresh token 多久过期，大于 0，如 720h。
	RefreshTTL time.Duration `mapstructure:"refresh_ttl"`
}

// Validate 检查三项配置，有问题的项一次都列出来，每条以配置的路径开头。
// 错误里只说密钥有几个字节，不带密钥的值。
func (c Config) Validate() error {
	var errs []error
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
		Boot: func(_ context.Context, a *app.App) error {
			cfg, err := loadConfig(a)
			if err != nil {
				return err
			}
			signer, err := iauth.NewTokenSigner([]byte(cfg.SigningSecret), cfg.AccessTTL)
			if err != nil {
				return err
			}
			// 找账号、找租户用那两个模块的业务规则，不直接查它们的表；没配数据库时这里就返回错误
			accounts, err := account.NewUsecase(a)
			if err != nil {
				return err
			}
			tenantUC, err := tenants.NewUsecase(a)
			if err != nil {
				return err
			}
			repo := data.NewRefreshTokenRepo(data.NewData(a.DB.MustDefault()))
			uc := biz.NewTokenUsecase(repo, accounts, tenantUC, signer, cfg.RefreshTTL, a.Log.Channel(moduleName))
			svc = service.NewTokenService(uc)
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
	}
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
