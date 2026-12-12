// Package webhook 是 Kafka 队列的示例模块：POST /webhooks/{source} 把请求体原样写进 Kafka 上的 topic
// webhook_received，立即响应 202；消费者 webhook_process 在 queue consumer run 进程里逐条处理，
// 内容不是合法的 JSON 时直接进死信。适合量大、要尽快返回的外部接入。
//
// 模块内和 article 一样分成 entry、service、biz、data 四层：
//
//	entry    入口层：HTTP 接口（http.go）、队列的消费者（queue.go）
//	service  应用层：输入输出类型和校验，调用 WebhookUsecase
//	biz      领域对象 Event、发送事件的接口 EventQueue、业务规则 WebhookUsecase
//	data     EventQueue 的实现：发送到 mqueue 的 topic
//
// topic 和消费者在 config/config.yaml 的 queue 段里声明，名字见下面的常量。
package webhook

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/data"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/entry"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一致。
const (
	// topicReceived 是收到的 webhook，在 kafka 连接上。
	topicReceived = "webhook_received"
	// consumerProcess 是处理 webhook 的消费者。名字也是 Kafka 的消费组 ID，上线后不要改，改名后会按 start 重新开始读。
	consumerProcess = "webhook_process"
)

// translations 是本模块的翻译文件，用 make lang 更新（子包里的文本也写在这里）。
//
//go:embed translations
var translations embed.FS

// Module 返回 webhook 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var svc *service.WebhookService
	return app.Module{
		Name:         "webhook",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		// 发送用的 topic 在 Boot 里取：a.Queue 已经按配置创建好，topic 没在配置里声明时启动失败
		Boot: func(_ context.Context, a *app.App) error {
			queue := data.NewEventQueue(a.Queue.MustTopic(topicReceived))
			svc = service.NewWebhookService(biz.NewWebhookUsecase(queue, a.Log.Channel("webhook")))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// app.New 创建队列时调用，这时还没有 Boot，svc 是 nil；交给消费者的是取 svc 的函数，处理消息时已经 Boot
		Consumers: func(*app.App) []mqueue.Consumer {
			q := entry.NewQueue(func() *service.WebhookService { return svc })
			return []mqueue.Consumer{{Name: consumerProcess, Topics: []string{topicReceived}, Handler: q.Process}}
		},
	}
}
