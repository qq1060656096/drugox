package entry

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot/service"
)

// Command 返回 bot 命令：
//
//	bot ask <question>   在终端里问一个问题，打印回答，不需要企业微信和队列
//	bot run              连上企业微信，把收到的问题发到队列，一直运行
//
// svc、client 在执行命令时调用，那时应用已经 Boot。
// 帮助文字用 lctx 翻译，和应用自带命令的帮助同一种语言；执行时的提示语用 cmd.Context() 翻译，按 lang.default_language。
func Command(lctx context.Context, svc func() *service.BotService, client func() *iwecom.Client) *cobra.Command {
	cmd := &cobra.Command{Use: "bot", Short: mlang.T(lctx, "Answer questions with an agent CLI, in the terminal or in WeCom")}

	ask := &cobra.Command{
		Use:     "ask <question>",
		Short:   mlang.T(lctx, "Ask a question in the terminal and print the answer, without WeCom"),
		Example: `  bot ask "How many books can I borrow?"`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// 按 Ctrl+C 时取消 ctx，CLI 才会跟着结束
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			// 标准输出只有回答，CLI 执行的过程写到标准错误
			out, err := svc().AskQuestion(ctx, &service.AskQuestionInput{Question: args[0], Progress: cmd.ErrOrStderr()})
			if err != nil {
				return err
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), out.Answer)
			return err
		},
	}

	run := &cobra.Command{
		Use:   "run",
		Short: mlang.T(lctx, "Receive questions from WeCom and send them to the queue until stopped"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			// 框架不给模块的命令处理信号，常驻的命令要自己处理
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			return client().RunBatch(ctx, func(ctx context.Context, messages []*iwecom.Message) []iwecom.Result {
				return receive(ctx, svc(), messages)
			})
		},
	}

	cmd.AddCommand(ask, run)
	return cmd
}

// receive 把文字问题一起送到队列，等持久化成功后才回执。图片等没有文字的消息单独提示。
func receive(ctx context.Context, svc *service.BotService, messages []*iwecom.Message) []iwecom.Result {
	out := make([]iwecom.Result, len(messages))
	inputs := make([]service.SubmitQuestionInput, 0, len(messages))
	var positions []int
	for i, m := range messages {
		if m.Text == "" {
			out[i].Reply = mlang.T(ctx, "Only text is supported for now")
			continue
		}
		positions = append(positions, i)
		inputs = append(inputs, service.SubmitQuestionInput{ChatID: m.ChatID, MsgID: m.ID, Text: m.Text, ResponseURL: m.ResponseURL})
	}
	for j, err := range svc.SubmitQuestions(ctx, inputs) {
		i := positions[j]
		if err != nil {
			out[i] = iwecom.Result{Reply: mlang.T(ctx, "Unable to answer right now, please try again later"), Err: err}
		} else {
			out[i].Reply = mlang.T(ctx, "Got it, thinking...")
		}
	}
	return out
}
