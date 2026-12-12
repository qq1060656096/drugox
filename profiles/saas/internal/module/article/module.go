// Package article 是示例模块：文章的增删改查，用到租户库、按租户隔离的缓存和多语言。
// 新增模块时照着它写，也可以用 drugox module new 以它为样板生成。
//
// 文章存在当前租户的库里：HTTP 请求的租户由租户中间件从请求头 x-tenant-id 取出，命令行用 --tenant 指定；
// data 层通过 internal/infra/tenantdb 切到租户库，缓存用 scope: tenant 的 bin。
//
// 模块内参考 Kratos 分层，依赖方向是 entry → service → biz ← data：
//
//	entry    入口层：HTTP 接口（http.go）、命令行子命令（cmd.go），把调用方的输入转成 service 的输入，按调用方的方式输出
//	service  应用层：各入口共用的输入输出类型和校验，转成 biz.Article 调用 ArticleUsecase；不知道是谁在调用
//	biz      领域对象 Article、存取接口 ArticleRepo、业务规则 ArticleUsecase；不依赖 HTTP、数据库和缓存
//	data     ArticleRepo 的实现：在租户库上用 gorm 存取表 articles，单篇文章的读缓存和缓存失效
//
// 本包只负责组装：Boot 里按 data → biz → service 创建，Routes 里注册 HTTP 接口，Commands 里注册命令行入口。
// 翻译在 translations 目录；表结构写在项目根目录 migrations/business/ 的迁移文件里（文件名里的模块是 article），
// 由应用的 migrate up 命令在每个租户库上执行。
package article

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/profiles/saas/internal/infra/tenantdb"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/data"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/entry"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文本也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 article 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.ArticleService
	return app.Module{
		Name:         "article",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			repo := data.NewArticleRepo(tenantdb.New(a.DB), a.Cache.MustBin("tenant"))
			svc = service.NewArticleService(biz.NewArticleUsecase(repo))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// 构造命令时还没有 Boot，svc 是 nil，交给命令的是取 svc 的函数，执行命令时 Boot 已经创建好 svc
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(func() *service.ArticleService { return svc })}
		},
	}
}
