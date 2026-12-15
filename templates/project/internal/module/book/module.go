// Package book 是图书示例的馆藏模块：登记图书（ISBN 去掉空格和连字符后在馆内唯一，重复登记不覆盖原书）、
// 查询、修改、删除，记录每本书的册数和可借册数，详情读缓存。S1 到 S5 都用它。
//
// 入口：命令行 book add/get/list 登记和查询，HTTP /books 查询、修改和删除（见 entry 包）。
// 借阅模块通过 stock 包在自己的事务里借出、还回一册，并在提交后删除详情缓存。
// 表结构见项目 migrations/business/ 里模块是 book 的迁移。
package book

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/service"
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
		Boot: func(_ context.Context, a *app.App) (err error) {
			svc, err = NewService(a)
			return err
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(func() *service.BookService { return svc })}
		},
	}
}

// NewService 用应用的业务库和缓存 bin default 创建图书服务。导入模块用它在消费者里登记图书。
func NewService(a *app.App) (*service.BookService, error) {
	if a.DB == nil || a.Cache == nil {
		return nil, errors.New("book: database and cache must be configured (see config/config.yaml)")
	}
	cache, err := a.Cache.Bin("default")
	if err != nil {
		return nil, err
	}
	return service.New(bizdb.New(a.DB), cache), nil
}
