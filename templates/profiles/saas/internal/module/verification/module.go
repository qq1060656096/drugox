// Package verification 是验证码模块：给手机号发验证码、验验证码，管公共库的表 verification_code、verification_contact，数据不分租户。
// 注册租户（tenants 模块）时用它确认手机号是本人的。
//
// 入口：HTTP POST /public/sms/send-code 发验证码。这一版不真的发短信，验证码打在日志里，上线前要换，见 sms 包。
// 给别的模块用的有两样：NewUsecase 返回的 CodeUsecase.CheckCode 验验证码，
// txn 包的 Consume 在调用方的事务里把验证码标成用掉。
//
// 配置段 verification（config/config.yaml）：overseas_codes 是允许发验证码的境外区号，见 Config。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go；sms 包实现 biz 的 Sender。
// 在 NewUsecase 和 Boot 里按 data → biz → service 组装。
package verification

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/verification/sms"
)

// moduleName 是模块名，也是配置段和日志通道的名字。
const moduleName = "verification"

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Config 是配置段 verification。
type Config struct {
	// OverseasCodes 是允许发验证码的境外区号，不带加号，如 "852"、"44"；空表示只给大陆手机号发。
	OverseasCodes []string `mapstructure:"overseas_codes"`
}

// Module 返回 verification 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册，用它的模块要排在它后面。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.CodeService
	return app.Module{
		Name:         moduleName,
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, err := readConfig(a)
			return err
		},
		Boot: func(_ context.Context, a *app.App) error {
			uc, err := NewUsecase(a)
			if err != nil {
				return err
			}
			svc = service.NewCodeService(uc)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(iscope.Middleware(a.DB))
			entry.NewHTTP(svc).Routes(r)
		},
	}
}

// NewUsecase 用应用的默认库（公共库）、日志和配置段 verification 创建验证码的业务规则 CodeUsecase。
// 其他模块用它验验证码，如注册租户。
// 调用时由服务在 ctx 中传入公共库作用域。
func NewUsecase(a *app.App) (*biz.CodeUsecase, error) {
	if a.DB == nil {
		return nil, errors.New("verification: database must be configured (see config/config.yaml)")
	}
	cfg, err := readConfig(a)
	if err != nil {
		return nil, err
	}

	// 上线前把 sms.NewLog 换成真的短信服务，见 sms 包
	sender := sms.NewLog(a.Log.Channel(moduleName), cfg.OverseasCodes)
	return biz.NewCodeUsecase(service.WithCodeSaveTransaction(data.NewCodeRepo()), sender), nil
}

// readConfig 读配置段 verification。
func readConfig(a *app.App) (Config, error) {
	var cfg Config
	if err := a.Config.Decode(moduleName, &cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}
