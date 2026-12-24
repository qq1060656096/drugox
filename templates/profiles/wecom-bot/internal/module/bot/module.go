// Package bot 是企业微信机器人模块：收到问题后执行本机的 agent CLI，把它的回答发回去。
//
// 模块只有一个用例，也没有数据库，所以没有分层：
//
//	module.go  模块的定义和配置段 bot 的 Config
//	cmd.go     bot 命令和 bot ask：在终端里问，不需要企业微信
//	run.go     bot run：连上企业微信，收消息、回复，一直运行
//	bot.go     问答的规则：拼提示、记历史、排队
//	texts.go   发给用户的文字
//
// 执行 CLI 用 internal/infra/iagent，收发企业微信的消息用 internal/infra/iwecom。
package bot

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

// moduleName 是模块名，也是配置段和日志通道的名字。
const moduleName = "bot"

// translations 是本模块的翻译文件，用 make lang 更新。
//
//go:embed translations
var translations embed.FS

// Config 是配置段 bot，各项的说明和默认写法见 config/config.yaml。
type Config struct {
	// KnowledgeDir 是资料目录，CLI 在这里运行。
	KnowledgeDir string `mapstructure:"knowledge_dir"`
	// Instructions 是放在每个问题前面的要求。
	Instructions string `mapstructure:"instructions"`
	// Agent 说明执行哪个 CLI。
	Agent AgentConfig `mapstructure:"agent"`
	// MaxConcurrent 是最多同时执行几个 CLI，再多的问题排队。
	MaxConcurrent int `mapstructure:"max_concurrent"`
	// HistoryTurns 是每个人在每个会话里记最近几轮问答，0 表示不记。
	HistoryTurns int `mapstructure:"history_turns"`
	// WeCom 是企业微信的机器人，只有 bot run 用。
	WeCom WeComConfig `mapstructure:"wecom"`
}

// AgentConfig 是 bot.agent：执行哪个 CLI。
type AgentConfig struct {
	// Command 是命令和它的参数：问题从标准输入传进去，标准输出就是回答。
	Command []string `mapstructure:"command"`
	// Timeout 是执行一次最多用多久。
	Timeout time.Duration `mapstructure:"timeout"`
}

// WeComConfig 是 bot.wecom：连哪个机器人。
type WeComConfig struct {
	// URL 是长连接的地址。
	URL string `mapstructure:"url"`
	// BotID 是智能机器人的 BotID，只用 bot ask 时可以为空。
	BotID string `mapstructure:"bot_id"`
	// Secret 是智能机器人长连接的 Secret，只用 bot ask 时可以为空。
	Secret string `mapstructure:"secret"`
}

// Validate 检查配置，有问题的项一次都列出来，每条以配置的路径开头。
//
// 这里不检查的有三项：资料目录在不在，由 iagent.New 检查；CLI 装没装，由 Bot.Check 检查；
// BotID 和 Secret 只有 bot run 要用，由它自己检查。
func (c Config) Validate() error {
	var errs []error
	if len(c.Agent.Command) == 0 || c.Agent.Command[0] == "" {
		errs = append(errs, errors.New("bot.agent.command: must not be empty"))
	}
	if c.Agent.Timeout <= 0 || c.Agent.Timeout > maxAgentTimeout {
		errs = append(errs, fmt.Errorf("bot.agent.timeout: must be greater than 0 and at most %s, got %s", maxAgentTimeout, c.Agent.Timeout))
	}
	if c.MaxConcurrent < 1 {
		errs = append(errs, fmt.Errorf("bot.max_concurrent: must be at least 1, got %d", c.MaxConcurrent))
	}
	if c.HistoryTurns < 0 {
		errs = append(errs, fmt.Errorf("bot.history_turns: must be at least 0, got %d", c.HistoryTurns))
	}
	return errors.Join(errs...)
}

// Module 返回 bot 模块，在 cmd/app/main.go 的 app.Options 的 Modules 里注册。
func Module() app.Module {
	// app 要求 Translations 的根目录下直接是 <语言>.toml；目录名是合法路径，fs.Sub 不会出错
	tr, _ := fs.Sub(translations, "translations")
	var b *Bot
	return app.Module{
		Name:         moduleName,
		Translations: tr,
		// Boot 不能连企业微信：执行每个模块命令（如 bot ask）前都会 Boot，而一个机器人只能有一条连接，
		// 在这里连上会把正在运行的 bot run 踢掉。连接由 bot run 自己建
		Boot: func(_ context.Context, a *app.App) error {
			var cfg Config
			if err := a.Config.Decode(moduleName, &cfg); err != nil {
				return err
			}
			if err := cfg.Validate(); err != nil {
				return err
			}
			runner, err := iagent.New(iagent.Config{
				Command: cfg.Agent.Command,
				Dir:     cfg.KnowledgeDir,
				Timeout: cfg.Agent.Timeout,
				DropEnv: []string{"WECOM_BOT_ID", "WECOM_BOT_SECRET"}, // CLI 用不到，不让它看到
			})
			if err != nil {
				// 命令和时间 Validate 检查过了，剩下的是资料目录不对
				return fmt.Errorf("bot.knowledge_dir: %w", err)
			}
			b = newBot(cfg, runner, runner.Check, a.Log.Channel(moduleName))
			return nil
		},
		Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {
			return []*cobra.Command{command(lctx, func() *Bot { return b })}
		},
	}
}
