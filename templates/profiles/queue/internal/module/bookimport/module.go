// Package bookimport 是图书示例的批量导入模块，图书本身由 book 模块管理。HTTP 一次提交一批图书，
// 每本书一条消息发到 topic book.import，只发送、不入库；消费组 book.importer 逐条校验并按 ISBN 登记
// （已登记的不覆盖），无效的书进死信 book.importer.dlq。
//
// 服务（make run）只发送；消费者另开进程运行（make consumer），没运行时消息积压在队列里。
// 用到的 topic、生产者和消费组在 config/config.yaml 的 queue 段，名字见下面的常量。依赖 book 模块。
package bookimport

import (
	"context"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/book"
	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/bookimport/entry"
	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/bookimport/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应，改名时两处一起改。
const (
	connection    = "main"          // queue 段里的连接
	producer      = "bookimport"    // 发送导入请求的生产者
	topicImport   = "book.import"   // 导入请求，每本书一条，key 是规范化的 ISBN
	groupImporter = "book.importer" // 校验并登记的消费组
)

// Module 返回 bookimport 模块，注册在 book 后面。
func Module() app.Module {
	var svc *service.BookImportService
	return app.Module{
		Name:     "bookimport",
		Requires: []string{"book"},
		Boot: func(_ context.Context, a *app.App) error {
			books, err := book.NewUsecase(a) // book 模块的业务规则，用同一个库
			if err != nil {
				return err
			}
			p, err := a.Queue.MustConnection(connection).Producer(producer)
			if err != nil {
				return err
			}
			svc = service.NewBookImportService(books, p, topicImport)
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(*app.App) []app.Consumer {
			c := entry.NewConsumer(func() *service.BookImportService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupImporter, Handler: c.BookImport},
			}
		},
	}
}
