// Package book 是图书示例的馆藏模块：登记图书（ISBN 去掉空格和连字符后在馆内唯一，重复登记不覆盖原书）、
// 查询、修改、删除，记录每本书的册数和可借册数。所有图书示例都用它。
//
// 分层和命名照 Kratos：data.NewBookRepo、biz.NewBookUsecase、service.NewBookService，
// 在 NewUsecase 和 Boot 里按 data → biz → service 组装。
// 入口：命令行 book add/get/list 登记和查询，HTTP /books 查询、修改和删除（见 entry 包）。
// 借阅模块通过 stock 包在自己的事务里借出、还回一册。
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

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/data"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/service"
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
			svc = service.NewBookService(uc, data.Tenancy)
			return nil
		},
		Routes: func(r chi.Router, a *app.App) { entry.NewHTTP(svc).Routes(r.With(data.Tenancy.Middleware(a.DB))) },
		Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
			cmd := entry.Command(lctx, data.Tenancy.Command(a), func() *service.BookService { return svc })
			idb.Flags(lctx, cmd, data.Tenancy) // 分租户时加 --tenant-id
			return []*cobra.Command{cmd}
		},
	}
}

// NewUsecase 用应用的业务库创建馆藏的业务规则 BookUsecase（库随 data.Tenancy）。
// 其他模块用它调用馆藏，如导入模块在消费者里登记图书。
func NewUsecase(a *app.App) (*biz.BookUsecase, error) {
	if a.DB == nil {
		return nil, errors.New("book: database must be configured (see config/config.yaml)")
	}

	return biz.NewBookUsecase(data.NewBookRepo()), nil
}
