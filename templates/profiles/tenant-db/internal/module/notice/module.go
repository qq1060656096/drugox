// Package notice 是图书示例的可借提醒模块：读者订阅借完了的书，还书使可借册数从 0 变成 1 时，
// 后台给每位订阅者发一条模拟提醒（记一条通知、写一行日志）。
//
// 流程：还书的事务里把还书事件写进发件箱 notice_outbox（ReturnHook 接到 lending 模块）→ 提交后发到 topic
// notice.available → 消费组 notice.notifier 给在等这本书的读者发提醒。每位读者对同一个事件只有一条通知：
// 重复投递跳过已经通知的读者，部分读者失败时整条消息重试或进死信 notice.notifier.dlq，重试和重放死信只补发失败的读者。
// 发件箱里没发出去的事件由任务 notice:relay（job run notice:relay）补发，分租户时逐个馆处理。
//
// 分层和命名照 Kratos：newNoticeService 里按 data.NewNoticeRepo、biz.NewNoticeUsecase、
// service.NewNoticeService 组装。配置段 notice（config/config.yaml）见 service.Config。依赖 book、lending 模块。
package notice

import (
	"context"
	"embed"
	"errors"
	"io/fs"

	"github.com/go-chi/chi/v5"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mjob"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/lending/event"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/data"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/entry"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应，改名时两处一起改。
const (
	connection     = "main"             // queue 段里的连接
	producer       = "notice"           // 发送可借事件的生产者
	topicAvailable = "notice.available" // 可借事件，key 是图书（多租户项目带租户）
	groupNotifier  = "notice.notifier"  // 给订阅者发提醒的消费组
)

//go:embed translations
var translations embed.FS

// Module 返回 notice 模块，注册在 book、lending 后面。
func Module() app.Module {
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.NoticeService
	return app.Module{
		Name:         "notice",
		Requires:     []string{"book", "lending"},
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, err := loadConfig(a)
			return err
		},
		Boot: func(_ context.Context, a *app.App) (err error) {
			svc, err = newNoticeService(a)
			return err
		},
		Routes: func(r chi.Router, a *app.App) { entry.NewHTTP(svc).Routes(r.With(data.Tenancy.Middleware(a.DB))) },
		Commands: func(lctx context.Context, a *app.App) []*cobra.Command {
			cmd := entry.Command(lctx, data.Tenancy.Command(a), func() *service.NoticeService { return svc })
			idb.Flags(lctx, cmd, data.Tenancy) // 分租户时加 --tenant-id
			return []*cobra.Command{cmd}
		},
		Jobs: func(a *app.App) []mjob.Job {
			return []mjob.Job{{
				Name:        "relay",
				Description: "Send the return events left in the outbox to the queue, for every tenant",
				Run: func(ctx context.Context) error {
					return data.Tenancy.Each(ctx, a.DB, func(ctx context.Context) error {
						sent, err := svc.FlushOutbox(ctx)
						a.Log.Channel("notice").InfoContext(ctx, "outbox relayed", "sent", sent)
						return err
					})
				},
			}}
		},
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(a *app.App) []app.Consumer {
			c := entry.NewConsumer(func() *service.NoticeService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupNotifier, Handler: data.Tenancy.Consumer(a.DB, c.BookAvailable)},
			}
		},
	}
}

// ReturnHook 创建还书钩子，在 cmd/app/main.go 里接到 lending 模块：lending.Module(notice.ReturnHook)。
func ReturnHook(a *app.App) (event.Hook, error) {
	svc, err := newNoticeService(a)
	if err != nil {
		return nil, err
	}
	return svc.ReturnHook(), nil
}

// newNoticeService 用应用的业务库、队列和配置段 notice 按 data → biz → service 创建 NoticeService。
func newNoticeService(a *app.App) (*service.NoticeService, error) {
	if a.DB == nil || a.Queue == nil {
		return nil, errors.New("notice: database and queue must be configured (see config/config.yaml)")
	}
	cfg, err := loadConfig(a)
	if err != nil {
		return nil, err
	}
	p, err := a.Queue.MustConnection(connection).Producer(producer)
	if err != nil {
		return nil, err
	}
	log := a.Log.Channel("notice")
	uc := biz.NewNoticeUsecase(data.NewNoticeRepo(), cfg.Drill(), log)
	return service.NewNoticeService(uc, p, topicAvailable, cfg, log, data.Tenancy), nil
}

// loadConfig 读配置段 notice，没配的项用默认值。
func loadConfig(a *app.App) (service.Config, error) {
	cfg := service.Config{PublishAfterCommit: true}
	if err := a.Config.Decode("notice", &cfg); err != nil {
		return service.Config{}, err
	}
	return cfg, nil
}
