// Package goods 是商品模块：商家管自己的商品，新建、查、改、删、分页列出。
// 表 goods 在业务库里，每个业务库各有一张，按 tenant_id 分租户，互相看不到。
// 不叫 product：项目的说明用 go tool drugox module new product 演示怎么生成模块，会重名。
//
// 接口要登录后才能用，当前租户由 oauth 模块的鉴权从 token 里得到，所以依赖 oauth 模块。
// 接口写好了（见 entry 包），现在还没有挂出去：等 oauth 模块有了鉴权中间件再挂，见 Module 里的说明。没有命令行。
//
// 按 entry → service → biz ← data 分层，各层放什么见各个子包的 doc.go。
// 表结构见项目迁移目录里模块是 goods 的迁移（migrations/business/）。
package goods

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/data"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/entry"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文字也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 goods 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	return app.Module{
		Name:         "goods",
		Requires:     []string{"oauth"}, // 这些模块在 main.go 里要注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil {
				return errors.New("goods: database must be configured (see config/config.yaml)")
			}
			d := data.NewData(idb.New(a.DB, data.Tenancy))
			svc := service.NewGoodsService(biz.NewGoodsUsecase(data.NewGoodsRepo(d)))
			// 接口先组装好，不挂路由：现在还没有鉴权，挂出去就是没登录也能进。
			// 等 oauth 模块有了鉴权中间件，把它存到 Boot 外面的变量，在 Module 的 Routes 字段里先挂中间件，再注册这些接口
			_ = entry.NewHTTP(svc)
			return nil
		},
	}
}
