package bot

import (
	"context"
	"errors"
	"fmt"
	"strings"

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
//
// 标准输出只有回答，“正在思考”写到标准错误，所以可以把回答重定向到文件。
// 这个命令给开发者用，出错时返回真正的原因，包括 CLI 的退出码和标准错误的最后一段，不换成给用户的文字。
func askCommand(lctx context.Context, bot func() *Bot) *cobra.Command {
	return &cobra.Command{
		Use:     "ask <question>",
		Short:   mlang.T(lctx, "Ask a question in the terminal and print the answer, without WeCom"),
		Example: `  bot ask "How many books can I borrow?"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, question := cmd.Context(), args[0]
			if strings.TrimSpace(question) == "" {
				return errors.New(emptyQuestionText(ctx))
			}
			b := bot()
			if err := b.Check(); err != nil {
				return err
			}
			fmt.Fprintln(cmd.ErrOrStderr(), thinkingText(ctx, 0))
			// 只问一个问题，不会排队，也没有历史，键是什么都一样
			answer, err := b.Ask(ctx, "terminal", question, nil)
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), answer)
			return err
		},
	}
}
