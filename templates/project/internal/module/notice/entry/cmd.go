package entry

import (
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	bookentry "github.com/qq1060656096/drugox/templates/project/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/notice/service"
)

// Command 返回 notice 命令：
//
//	notice outbox                       打印发件箱里还没发到队列的还书事件
//	notice subscriptions [--book <id>]  打印订阅：status、attempts、last_error 看发送情况
//	notice list [--reader <id>]         打印已发出的通知
//
// 多租户项目还要加 --tenant <租户 ID>。
func Command(svc func() *service.Notifier) *cobra.Command {
	cmd := &cobra.Command{Use: "notice", Short: "Inspect book-available notices"}
	bizdb.Flags(cmd)

	outbox := &cobra.Command{
		Use:   "outbox",
		Short: "Print the return events not yet sent to the queue",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().Outbox(ctx)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}

	var bookID uint64
	subs := &cobra.Command{
		Use:   "subscriptions",
		Short: "Print subscriptions with their send status",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().Subscriptions(ctx, bookID)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}
	subs.Flags().Uint64Var(&bookID, "book", 0, "only subscriptions to this book")

	var readerID uint64
	list := &cobra.Command{
		Use:   "list",
		Short: "Print the notices sent",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().Notifications(ctx, readerID)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}
	list.Flags().Uint64Var(&readerID, "reader", 0, "only notices to this reader")

	cmd.AddCommand(outbox, subs, list)
	return cmd
}
