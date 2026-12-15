// Package product 是一个业务模块：记录的增删改查和分页，有 HTTP 和命令行两种入口，用到业务库、缓存和多语言。
// 它由 go tool drugox module new 生成，之后就是项目自己的代码，可以随意修改；以后再生成别的模块不会改动它。
//
// 模块内参考 Kratos 分层，依赖方向是 entry → service → biz ← data：
//
//	entry    入口层：HTTP 接口（http.go）、命令行子命令（cmd.go），把调用方的输入转成 service 的输入，按调用方的方式输出
//	service  应用层：各入口共用的输入输出类型和校验，转成 biz.Product 调用 ProductUsecase；不知道是谁在调用
//	biz      领域对象 Product、存取接口 ProductRepo、业务规则 ProductUsecase；不依赖 HTTP、数据库和缓存
//	data     ProductRepo 的实现：通过 internal/infra/bizdb 读写表 products，详情读缓存 bin default
//
// 本包只负责组装：Boot 里按 data → biz → service 创建，Routes 里注册 HTTP 接口，Commands 里注册命令行入口。
// 表结构写在项目 migrations/business/ 里模块是 product 的迁移文件中，由应用的 migrate up 执行（make init）：
// 单库项目建在业务库里，多租户项目建在每个租户的库里。模块不使用消息队列，不需要改队列配置。
package product

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/data"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文本也写在这里）。
//
//go:embed translations
var translations embed.FS

// cacheBin 是缓存详情用的 bin：配置里 cache.bins 的 default。是否真的缓存、是否按租户隔离由配置决定。
const cacheBin = "default"

// Module 返回 product 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.ProductService
	return app.Module{
		Name:         "product",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil || a.Cache == nil {
				return errors.New("product: database and cache must be configured (see config/config.yaml)")
			}
			cache, err := a.Cache.Bin(cacheBin)
			if err != nil {
				return err
			}
			repo := data.NewProductRepo(bizdb.New(a.DB), cache)
			svc = service.NewProductService(biz.NewProductUsecase(repo))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// 构造命令时还没有 Boot，svc 是 nil，交给命令的是取 svc 的函数，执行命令时 Boot 已经创建好 svc
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(func() *service.ProductService { return svc })}
		},
	}
}
