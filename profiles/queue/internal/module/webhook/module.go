// Package webhook 是消息队列的示例模块：POST /webhooks/{source} 把请求体原样发送到 topic webhook_received，
// 立即返回 202；消费者 webhook_process 在 queue consumer run 进程里处理，示例只检查是不是 JSON 并记一条日志。
//
// 它不是 drugox module new 的样板（样板是不用队列的 article），要写用队列的模块时照着它手写：
// 代码里用到的 topic 和消费者都要在 config/config.yaml 的 queue 段声明，消费者和配置一一对应，
// 多一个少一个都启动失败；新加的 topic 用 make migrate（queue topic create）在库里建出来。
package webhook

import (
	"context"
	"embed"
	"io/fs"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"
	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mqueue"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一致。
const (
	// topicReceived 是收到的 webhook，key 是来源，同一个来源的消息在同一个分区里按收到的顺序处理。
	topicReceived = "webhook_received"
	// consumerProcess 是处理 webhook 的消费者。名字也是消费组 ID，上线后不要改，改名后会按 start 重新开始读。
	consumerProcess = "webhook_process"
)

// translations 是本模块的翻译文件，用 make lang 更新。
//
//go:embed translations
var translations embed.FS

// Module 返回 webhook 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var topic publisher
	return app.Module{
		Name:         "webhook",
		Requires:     []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		Translations: tr,
		// 发送用的 topic 在 Boot 里取：a.Queue 已经按配置创建好，topic 没在配置里声明时启动失败
		Boot: func(_ context.Context, a *app.App) error {
			topic = a.Queue.MustTopic(topicReceived)
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) {
			r.Post("/webhooks/{source}", mhttpx.Handle(handleReceive(topic)))
		},
		// app.New 创建队列时调用，这时日志已经创建、还没有 Boot；处理函数执行时应用已经 Boot
		Consumers: func(a *app.App) []mqueue.Consumer {
			return []mqueue.Consumer{{
				Name:    consumerProcess,
				Topics:  []string{topicReceived},
				Handler: process(a.Log.Channel("webhook")),
			}}
		},
	}
}
