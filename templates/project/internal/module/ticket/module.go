// Package ticket 是一个业务模块：记录的增删改查和分页，有 HTTP 和命令行两种入口，用到业务库、缓存和多语言；
// 新建记录后发一条新建事件到消息队列，由本模块的消费者处理。
// 它由 go tool drugox module new 生成，之后就是项目自己的代码，可以随意修改；以后再生成别的模块不会改动它。
//
// 模块内参考 Kratos 分层，依赖方向是 entry → service → biz ← data：
//
//	entry    入口层：HTTP 接口（http.go）、命令行子命令（cmd.go）、消费者（consumer.go），把调用方的输入转成 service 的输入，按调用方的方式输出
//	service  应用层：各入口共用的输入输出类型和校验，转成 biz.Ticket 调用 TicketUsecase；不知道是谁在调用
//	biz      领域对象 Ticket、存取接口 TicketRepo、业务规则 TicketUsecase；不依赖 HTTP、数据库和缓存
//	data     TicketRepo 的实现：通过 internal/infra/bizdb 读写表 tickets，详情读缓存 bin default
//
// 本包只负责组装：Boot 里按 data → biz → service 创建，Routes 里注册 HTTP 接口，Commands 里注册命令行入口，
// Consumers 里注册消费者。表结构写在项目 migrations/business/ 里模块是 ticket 的迁移文件中，由应用的 migrate up
// 执行（make init）：单库项目建在业务库里，多租户项目建在每个租户的库里。
//
// 用到的 topic、生产者和消费组在 config/config.yaml 的 queue 段，名字见下面的常量，make init 建出 topic 和消费组。
// 服务（make run）只发送；消费者另开进程运行（make consumer），没运行时事件积压在队列里。
// 多租户项目里事件带着租户 ID，消费者处理时 ctx 里是同一个租户。
package ticket

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/data"
	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/service"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文本也写在这里）。
//
//go:embed translations
var translations embed.FS

// cacheBin 是缓存详情用的 bin：配置里 cache.bins 的 default。是否真的缓存、是否按租户隔离由配置决定。
const cacheBin = "default"

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应。
const (
	connection   = "main"           // queue 段里的连接
	producer     = "ticket"         // 发送新建事件的生产者
	topicCreated = "ticket.created" // 新建事件，key 是记录 ID
	groupAudit   = "ticket.audit"   // 处理新建事件的消费组
)

// Module 返回 ticket 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.TicketService
	return app.Module{
		Name:         "ticket",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		Boot: func(_ context.Context, a *app.App) error {
			if a.DB == nil || a.Cache == nil || a.Queue == nil {
				return errors.New("ticket: database, cache and queue must be configured (see config/config.yaml)")
			}
			cache, err := a.Cache.Bin(cacheBin)
			if err != nil {
				return err
			}
			p, err := a.Queue.MustConnection(connection).Producer(producer)
			if err != nil {
				return err
			}
			repo := data.NewTicketRepo(bizdb.New(a.DB), cache)
			svc = service.NewTicketService(biz.NewTicketUsecase(repo), service.WithEvents(p, topicCreated))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// 构造命令时还没有 Boot，svc 是 nil，交给命令的是取 svc 的函数，执行命令时 Boot 已经创建好 svc
		Commands: func(*app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(func() *service.TicketService { return svc })}
		},
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(a *app.App) {
			a.Queue.MustConnection(connection).MustConsumer(groupAudit,
				entry.Consumer(a.Log.Channel("ticket"), func() *service.TicketService { return svc }))
		},
	}
}
