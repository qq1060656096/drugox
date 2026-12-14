// Package webhook 是 Kafka 队列的示例模块：POST /webhooks/{source} 用生产者 webhook 把请求体原样发送到
// 连接 events（Kafka）上的 topic webhook.received，立即响应 202；消费组 webhook.process 在 queue consumer run
// 进程里逐条处理，内容不是合法的 JSON 时直接进死信。适合量大、要尽快返回的外部接入。
//
// 模块内和 article 一样分成 entry、service、biz、data 四层：
//
//	entry    入口层：HTTP 接口（http.go）、消费组的处理函数（queue.go）
//	service  应用层：输入输出类型和校验，调用 WebhookUsecase
//	biz      领域对象 Event、发送事件的接口 EventQueue、业务规则 WebhookUsecase
//	data     EventQueue 的实现：用 mqueue 的生产者发送
//
// 连接、topic、生产者和消费组在 config/config.yaml 的 queue 段里声明，名字见下面的常量。
package webhook

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/data"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/entry"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/webhook/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一致。
const (
	// queueConnection 是队列的连接，后端是 Kafka。
	queueConnection = "events"
	// producerWebhook 是发送 webhook 用的生产者。
	producerWebhook = "webhook"
	// topicReceived 是收到的 webhook。
	topicReceived = "webhook.received"
	// groupProcess 是处理 webhook 的消费组，就是 Kafka 的消费组。上线后不要改，改名相当于换成一个新的消费组，
	// 按 auto_offset_reset 重新开始读。
	groupProcess = "webhook.process"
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
		// 生产者在 Boot 里取：a.Queue 已经按配置创建好，连接、生产者没在配置里声明时启动失败
		Boot: func(_ context.Context, a *app.App) error {
			producer := a.Queue.MustConnection(queueConnection).MustProducer(producerWebhook)
			queue := data.NewEventQueue(producer, topicReceived)
			svc = service.NewWebhookService(biz.NewWebhookUsecase(queue, a.Log.Channel("webhook")))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// app.New 创建队列时调用，这时还没有 Boot，svc 是 nil；交给处理函数的是取 svc 的函数，处理消息时已经 Boot。
		// 消费组没在配置里声明时启动失败；配置里声明了、却没有模块注册的消费组同样启动失败
		Consumers: func(a *app.App) {
			q := entry.NewQueue(func() *service.WebhookService { return svc })
			a.Queue.MustConnection(queueConnection).MustConsumer(groupProcess, q.Process)
		},
	}
}
