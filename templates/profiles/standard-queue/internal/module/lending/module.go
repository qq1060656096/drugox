// Package lending 是图书示例的借阅模块：读者、借书、还书和本馆的借阅规则（每人最多借几本、借期几天）。
//
// 借书在一个事务里检查读者的借阅上限、借出一册（book 模块的 stock 包）、写借阅记录，
// 两个请求同时借最后一册时只有一个成功；还书在一个事务里写还书时间、还回一册、调用还书钩子。
//
// 分层和命名照 Kratos：Boot 里按 data.NewLendingRepo、biz.NewLendingUsecase、service.NewLendingService 组装。
// 配置段 lending（config/config.yaml）：fail_return 为 true 时还书在提交前失败，用来演练回滚。
// 依赖 book 模块；还书钩子（如 notice.ReturnHook）通过 Module 的参数接上。
// 表在应用的默认库里（config/config.yaml 的 database.default.default），和 book 的表同一个库：
// 借出、还回一册和写借阅记录在同一个事务里。表结构见项目迁移目录里模块是 lending 的迁移。
package lending

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/data"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/entry"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/service"
)

//go:embed translations
var translations embed.FS

// Config 是配置段 lending。
type Config struct {
	// MaxConcurrentWrites 是本进程同时执行的借阅写操作上限，0 不限制。
	MaxConcurrentWrites int `mapstructure:"max_concurrent_writes"`
	// FailReturn 为 true 时还书在提交前失败，演练回滚。
	FailReturn bool `mapstructure:"fail_return"`
}

// Module 返回 lending 模块，注册在 book 后面。hooks 创建还书钩子，按顺序在还书的事务里调用。
func Module(hooks ...event.HookFactory) app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.LendingService
	return app.Module{
		Name:         "lending",
		Requires:     []string{"book"},
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, err := loadConfig(a)
			return err
		},
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errors.New("lending: database must be configured (see config/config.yaml)")
			}
			cfg, err := loadConfig(a)
			if err != nil {
				return err
			}
			opts := service.Options{FailReturn: cfg.FailReturn, MaxConcurrentWrites: cfg.MaxConcurrentWrites}
			for _, f := range hooks {
				h, err := f(a)
				if err != nil {
					return err
				}
				opts.Hooks = append(opts.Hooks, h)
			}
			// 表在应用的默认库里，即 config/config.yaml 的 database.default.default
			if _, err := a.DB.Default(); err != nil {
				return err
			}
			svc = service.NewLendingService(biz.NewLendingUsecase(data.NewLendingRepo()), opts)
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx, func() *service.LendingService { return svc })}
		},
	}
}

// loadConfig 读配置段 lending。
func loadConfig(a *app.App) (Config, error) {
	var cfg Config
	if err := a.Config.Decode("lending", &cfg); err != nil {
		return Config{}, err
	}
	if cfg.MaxConcurrentWrites < 0 {
		return Config{}, errors.New("lending.max_concurrent_writes: must not be negative")
	}
	return cfg, nil
}

// ReaderExists 供其他模块检查读者是否存在，沿用调用方上下文里的库和事务。
func ReaderExists(ctx context.Context, id uint64) (bool, error) {
	return data.ReaderExists(ctx, id)
}
