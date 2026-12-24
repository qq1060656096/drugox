package bot

import (
	"log/slog"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

// Bot 回答问题：按配置拼出提示，执行 CLI 得到回答。bot ask 和 bot run 都用它。
type Bot struct {
	cfg    Config
	runner *iagent.Runner
	log    *slog.Logger
}

// newBot 创建 Bot，runner 执行 CLI，日志写到 log。
func newBot(cfg Config, runner *iagent.Runner, log *slog.Logger) *Bot {
	return &Bot{cfg: cfg, runner: runner, log: log}
}
