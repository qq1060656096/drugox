// Package goods 是商品模块：商家管自己的商品，新建、查、改、删、分页列出。
// 表 goods 在业务库里，每个业务库各有一张，按 tenant_id 分租户，互相看不到。
// 不叫 product：项目的说明用 go tool drugox module new product 演示怎么生成模块，会重名。
//
// 入口只有 HTTP（见 entry 包），没有命令行。Routes 先绑定公共库，再用 oauth 模块的中间件
// 验证 token，最后由 idb.BusinessMiddleware 按登录租户绑定业务库。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 表结构见项目迁移目录里模块是 goods 的迁移（migrations/business/）。
package goods

import (
	"context"
	"embed"
	"errors"
	"io/fs"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/service"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/oauth"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 goods 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		business     idb.BusinessConfig
		h            *entry.HTTP
		requireLogin func(http.Handler) http.Handler
	)
	return app.Module{
		Name:         "goods",
		Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errors.New("goods: database must be configured (see config/config.yaml)")
			}
			mw, err := oauth.RequireLogin(a)
			if err != nil {
				return err
			}
			requireLogin = mw
			if err := a.Config.Decode("database.business.default", &business); err != nil {
				return err
			}

			uc := biz.NewGoodsUsecase(data.NewGoodsRepo())
			h = entry.NewHTTP(service.NewGoodsService(uc))
			return nil
		},
		Routes: func(r chi.Router, a *app.App) {
			r.Use(requireLogin) // 写在注册路由前面，本模块的接口都要登录
			r.Use(idb.BusinessMiddleware(a.DB, business))
			h.Routes(r)
		},
	}
}
