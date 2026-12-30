// Package bot 是企业微信机器人模块：用户在企业微信里提问，由本机的 agent CLI（如 Codex）回答。
//
// 分两个进程运行，中间隔着队列：
//
//   - bot run 用长连接收问题，每个问题一条消息发到 topic bot.question，马上回复“正在思考”；
//   - 消费组 bot.answerer（make consumer）逐条执行 CLI，把回答发回企业微信，没运行时问题积压在队列里。
//
// 一个机器人同时只能有一条长连接，所以 bot run 只能运行一个；消费者不用长连接，可以多开。
// bot ask 在终端里直接问，不用企业微信和队列。
//
// 用到的 topic、生产者和消费组在 config/config.yaml 的 queue 段，名字见下面的常量。
package bot

import (
	"context"
	"embed"
	"io/fs"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot/entry"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot/service"
)

// moduleName 是模块名，也是配置段和日志通道的名字。
const moduleName = "bot"

// 队列里的名字，和 config/config.yaml 的 queue 段一一对应，改名时两处一起改。
const (
	connection    = "main"         // queue 段里的连接
	producer      = "bot"          // 发送问题的生产者
	topicQuestion = "bot.question" // 用户的问题，每个一条，key 是会话
	groupAnswerer = "bot.answerer" // 执行 CLI、回答的消费组
)

// translations 是本模块的翻译文件，用 make lang 更新。
//
//go:embed translations
var translations embed.FS

// Config 是配置段 bot，各项的说明见 config/config.yaml。
type Config struct {
	// Instructions 是放在每个问题前面的要求。
	Instructions string `mapstructure:"instructions"`
	// Agent 说明执行哪个 CLI。
	Agent iagent.Config `mapstructure:"agent"`
	// WeCom 是企业微信的机器人，只有 bot run 用。
	WeCom iwecom.Config `mapstructure:"wecom"`
}

// Module 返回 bot 模块。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var (
		svc    *service.BotService
		client *iwecom.Client
	)
	return app.Module{
		Name:         moduleName,
		Translations: tr,
		CheckConfig: func(a *app.App) error {
			_, _, err := loadConfig(a)
			return err
		},
		// Boot 不能连企业微信：执行每个命令前都会 Boot，在这里连上会把正在运行的 bot run 踢掉
		Boot: func(_ context.Context, a *app.App) error {
			cfg, agent, err := loadConfig(a)
			if err != nil {
				return err
			}
			p, err := a.Queue.MustConnection(connection).Producer(producer)
			if err != nil {
				return err
			}
			log := a.Log.Channel(moduleName)
			svc = service.NewBotService(cfg.Instructions, agent, p, topicQuestion, iwecom.Reply, log)
			client = iwecom.New(cfg.WeCom, log)
			return nil
		},
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{entry.Command(lctx, func() *service.BotService { return svc }, func() *iwecom.Client { return client })}
		},
		// Consumers 在 Boot 之前调用，处理消息时应用已经 Boot，那时再取 svc
		Consumers: func(*app.App) []app.Consumer {
			c := entry.NewConsumer(func() *service.BotService { return svc })
			return []app.Consumer{
				{Connection: connection, GroupID: groupAnswerer, Handler: c.Question},
			}
		},
	}
}

// loadConfig 读配置段 bot，并按其中的 agent 部分创建执行 CLI 的 Runner，配置不对时返回错误。
func loadConfig(a *app.App) (Config, *iagent.Runner, error) {
	var cfg Config
	if err := a.Config.Decode(moduleName, &cfg); err != nil {
		return Config{}, nil, err
	}
	cfg.Agent.DropEnv = []string{"WECOM_BOT_ID", "WECOM_BOT_SECRET"} // CLI 用不到，不让它看到
	agent, err := iagent.New(cfg.Agent)
	if err != nil {
		return Config{}, nil, err
	}
	return cfg, agent, nil
}
