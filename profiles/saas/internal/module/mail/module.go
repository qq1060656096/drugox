// Package mail 是数据库队列的示例模块：POST /mails 用生产者 mail 把邮件发送到连接 main 上的 topic mail.send
// （消息存在 MySQL 里），立即响应 202；消费组 mail.deliver 在 queue consumer run 进程里逐封发送，失败时原地重试，
// 次数用完后进死信。适合量不大、不想为它依赖 Kafka 的后台任务：消息和业务数据在同一个库里，运维只多几张表。
//
// 模块内和 article 一样分成 entry、service、biz、data 四层：
//
//	entry    入口层：HTTP 接口（http.go）、消费组的处理函数（queue.go）
//	service  应用层：输入输出类型和校验，调用 MailUsecase；别的模块发邮件时调用 MailService.Send
//	biz      领域对象 Mail、待发送邮件的队列 MailQueue、发送邮件的 Mailer、业务规则 MailUsecase
//	data     MailQueue 的实现（用 mqueue 的生产者发送）和 Mailer 的示例实现（只记日志）
//
// 连接、topic、生产者和消费组在 config/config.yaml 的 queue 段里声明，名字见下面的常量。本模块没有界面文本，
// 所以没有 translations 目录；加了 mlang.T 的文本后 make lang 会建出来，再像 article 一样嵌入。
package mail

import (
	"context"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/data"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/entry"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一致。
const (
	// queueConnection 是队列的连接，消息存在 MySQL 里。
	queueConnection = "main"
	// producerMail 是发送邮件用的生产者。
	producerMail = "mail"
	// topicSend 是待发送的邮件。
	topicSend = "mail.send"
	// groupDeliver 是发送邮件的消费组。上线后不要改，改名相当于换成一个新的消费组，按 auto_offset_reset 重新开始读。
	groupDeliver = "mail.deliver"
)

// Module 返回 mail 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	var svc *service.MailService
	return app.Module{
		Name:     "mail",
		Requires: []string{}, // 依赖的模块名，被依赖的模块要在 main.go 里注册在前面
		// 生产者在 Boot 里取：a.Queue 已经按配置创建好，连接、生产者没在配置里声明时启动失败
		Boot: func(_ context.Context, a *app.App) error {
			producer := a.Queue.MustConnection(queueConnection).MustProducer(producerMail)
			mailer := data.NewLogMailer(a.Log.Channel("mail"))
			svc = service.NewMailService(biz.NewMailUsecase(data.NewMailQueue(producer, topicSend), mailer))
			return nil
		},
		Routes: func(r chi.Router, _ *app.App) { entry.NewHTTP(svc).Routes(r) },
		// app.New 创建队列时调用，这时还没有 Boot，svc 是 nil；交给处理函数的是取 svc 的函数，处理消息时已经 Boot。
		// 消费组没在配置里声明时启动失败；配置里声明了、却没有模块注册的消费组同样启动失败
		Consumers: func(a *app.App) {
			q := entry.NewQueue(func() *service.MailService { return svc })
			a.Queue.MustConnection(queueConnection).MustConsumer(groupDeliver, q.Deliver)
		},
	}
}
