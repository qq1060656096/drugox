// Package book 演示通过 HTTP 和命令行批量提交图书，独立消费者逐条校验并写入 SQLite。
package book

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/data"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

// 队列里用到的名字，和 config/config.yaml 的 queue 段一一对应。
const (
	// queueConnection 是 queue 段里的连接名。
	queueConnection = "main"
	// producerName 是发送导入请求的生产者。
	producerName = "book"
	// topicImport 是导入请求的 topic，每本书一条消息。
	topicImport = "book.import"
	// groupImporter 是校验并入库的消费组。
	groupImporter = "book.importer"
)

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
			producer := a.Queue.MustConnection(queueConnection).MustProducer(producerName)
			svc = service.NewBookService(biz.NewBookUsecase(repo, data.NewPublisher(producer, topicImport)))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(getService)}
		},
		// Consumers 在 Boot 之前调用，处理函数执行时应用已经 Boot，那时再取服务
		Consumers: func(a *app.App) {
			a.Queue.MustConnection(queueConnection).MustConsumer(groupImporter, entry.Consumer(getService))
		},
	}
}
