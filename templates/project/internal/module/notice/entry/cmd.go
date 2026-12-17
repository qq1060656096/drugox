package entry

import (
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	bookentry "github.com/qq1060656096/drugox/templates/project/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/notice/service"
)

// Command 返回 notice 命令，打印的是 service 返回里的列表（Items）：
//
//	notice outbox                       打印发件箱里还没发到队列的还书事件
//	notice subscriptions [--book <id>]  打印订阅：status、attempts、last_error 看发送情况
//	notice list [--reader <id>]         打印已发出的通知
//
// 分租户时模块在 module.go 里用 bizdb.Flags 加上 --tenant-id <租户 ID>。
func Command(svc func() *service.NoticeService) *cobra.Command {
	cmd := &cobra.Command{Use: "notice", Short: "Inspect book-available notices"}

	outbox := &cobra.Command{
		Use:   "outbox",
		Short: "Print the return events not yet sent to the queue",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().ListOutbox(ctx, &service.ListOutboxRequest{})
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply.Items)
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
			reply, err := svc().ListSubscription(ctx, &service.ListSubscriptionRequest{BookID: bookID})
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply.Items)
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
			reply, err := svc().ListNotification(ctx, &service.ListNotificationRequest{ReaderID: readerID})
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply.Items)
		},
	}
	list.Flags().Uint64Var(&readerID, "reader", 0, "only notices to this reader")

	cmd.AddCommand(outbox, subs, list)
	return cmd
}
