// Package book 是图书示例的馆藏模块：登记图书（ISBN 去掉空格和连字符后在馆内唯一，重复登记不覆盖原书）、
// 查询、修改、删除，记录每本书的册数和可借册数，详情读缓存。所有图书示例都用它。
//
// 分层和命名照 Kratos：data.NewData、data.NewBookRepo、biz.NewBookUsecase、service.NewBookService，
// 在 NewUsecase 和 Boot 里按 data → biz → service 组装。
// 入口：命令行 book add/get/list 登记和查询，HTTP /books 查询、修改和删除（见 entry 包）。
// 借阅模块通过 stock 包在自己的事务里借出、还回一册，并在提交后删除详情缓存。
// 表结构见项目迁移目录里模块是 book 的迁移（分组随 data.Tenancy）。
package book

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/data"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/service"
)

//go:embed translations
var translations embed.FS

// Module 返回 book 模块，在 cmd/app/main.go 的 Modules 里注册，借阅、导入等模块要排在它后面。
func Module() app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.BookService
	return app.Module{
		Name:         "book",
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			uc, err := NewUsecase(a)
			if err != nil {
				return err
			}
			svc = service.NewBookService(uc)
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			cmd := entry.Command(lctx, func() *service.BookService { return svc })
			idb.Flags(lctx, cmd, data.Tenancy) // 分租户时加 --tenant-id
			return []*cobra.Command{cmd}
		},
	}
}

// NewUsecase 用应用的业务库和缓存创建馆藏的业务规则 BookUsecase（库和缓存的 bin 随 data.Tenancy）。
// 其他模块用它调用馆藏，如导入模块在消费者里登记图书。
func NewUsecase(a *app.App) (*biz.BookUsecase, error) {
	if a.DB == nil || a.Cache == nil {
		return nil, errors.New("book: database and cache must be configured (see config/config.yaml)")
	}
	cache, err := a.Cache.Bin(data.Tenancy.CacheBin())
	if err != nil {
		return nil, err
	}
	d := data.NewData(idb.New(a.DB, data.Tenancy), cache)
	return biz.NewBookUsecase(data.NewBookRepo(d)), nil
}
