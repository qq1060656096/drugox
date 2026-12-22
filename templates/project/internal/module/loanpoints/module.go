// Package loanpoints 是接入老系统的示例：消费老借阅系统写在已有 Kafka 里的还书消息，逐条调用它内网的积分接口。
// 老系统一行都不用改，补上的只是从 Kafka 到接口的这一段。
//
// 消费组 loanpoints.award 处理 topic legacy_returns：接口成功才算处理完；接口明确拒绝的、内容不对的消息
// 直接进死信 loanpoints.award.dlq，其他失败（连不上、超时、5xx）原地重试，次数用完后也进死信。
// 投递是至少一次，积分接口要按借阅号去重。
//
// topic 和消费组在 config/config.yaml 的 queue 段，接口的地址在 loanpoints 段（service.Config）。
// 本模块没有自己的表，只有 entry、service 两层；不发消息，没有生产者。消费者用 make consumer 单独运行。
package loanpoints

import (
	"context"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/project/internal/module/loanpoints/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/loanpoints/service"
)

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应。
const (
	connection = "main"             // queue 段里的连接
	groupAward = "loanpoints.award" // 给还书的读者加分的消费组
)

// Module 返回 loanpoints 模块。
func Module() app.Module {
	var svc *service.PointService
	return app.Module{
		Name: "loanpoints",
		Boot: func(_ context.Context, a *app.App) (err error) {
			var cfg service.Config
			if err := a.Config.Decode("loanpoints", &cfg); err != nil {
				return err
			}
			svc, err = service.NewPointService(cfg)
			return err
		},
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(*app.App) []app.Consumer {
			c := entry.NewConsumer(func() *service.PointService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupAward, Handler: c.LoanReturned},
			}
		},
	}
}
