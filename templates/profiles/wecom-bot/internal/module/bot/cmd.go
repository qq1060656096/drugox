package bot

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
)

// command 返回 bot 命令：
//
//	bot ask <question>   在终端里问一个问题，打印回答，不需要企业微信
//	bot run              连上企业微信，回答用户的问题，一直运行
//
// bot 在执行命令时调用，那时应用已经 Boot。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言；执行时的提示语用 cmd.Context() 翻译，按 lang.default_language。
func command(lctx context.Context, bot func() *Bot) *cobra.Command {
	cmd := &cobra.Command{Use: "bot", Short: mlang.T(lctx, "Answer questions with an agent CLI, in the terminal or in WeCom")}
	cmd.AddCommand(askCommand(lctx, bot), runCommand(lctx, bot))
	return cmd
}

// askCommand 返回 bot ask 命令：在终端里问一个问题，不需要企业微信。
func askCommand(lctx context.Context, bot func() *Bot) *cobra.Command {
	return &cobra.Command{
		Use:   "ask <question>",
		Short: mlang.T(lctx, "Ask a question in the terminal and print the answer, without WeCom"),
		Args:  cobra.ExactArgs(1),
		RunE: func(*cobra.Command, []string) error {
			return errors.New("bot ask is not implemented")
		},
	}
}
