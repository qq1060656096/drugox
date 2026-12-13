// Package book 演示通过 HTTP 和命令行批量提交图书，独立消费者逐条校验并写入 SQLite。
package book

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/data"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

const topicImport = "book_import"

//go:embed translations
var translations embed.FS

// Module 注册图书的 HTTP、命令行和队列入口。命令和消费者在 Boot 前注册，执行时再取服务。
func Module() app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.BookService
	getService := func() *service.BookService { return svc }
	return app.Module{
		Name:         "book",
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			repo := data.NewBookRepo(a.DB.MustDefault())
			queue := data.NewPublisher(a.Queue.MustTopic(topicImport))
			svc = service.NewBookService(biz.NewBookUsecase(repo, queue))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(getService)}
		},
		Consumers: func(*app.App) []mqueue.Consumer {
			return []mqueue.Consumer{{
				Name: "book_importer", Topics: []string{topicImport}, Handler: entry.Consumer(getService),
			}}
		},
	}
}
