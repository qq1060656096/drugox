package bot

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
)

// runCommand 返回 bot run 命令：连上企业微信，回答用户的问题，一直运行到收到信号或者被新连接踢掉。
func runCommand(lctx context.Context, bot func() *Bot) *cobra.Command {
	return &cobra.Command{
		Use:   "run",
		Short: mlang.T(lctx, "Connect to WeCom and answer questions until stopped"),
		Long: mlang.T(lctx, "Connect to WeCom over a WebSocket and answer the questions sent to the bot, in single and\n"+
			"group chats, until SIGINT or SIGTERM; a second signal exits at once.\n"+
			"It needs WECOM_BOT_ID and WECOM_BOT_SECRET, set in .env or in the environment, and the agent\n"+
			"CLI in bot.agent.command of config/config.yaml.\n"+
			"A bot has only one connection at a time: when another process connects with the same bot, this\n"+
			"one stops."),
		Args: cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			return errors.New("bot run is not implemented")
		},
	}
}
