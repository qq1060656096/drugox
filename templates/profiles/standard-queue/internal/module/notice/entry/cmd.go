package entry

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	bookentry "github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/service"
)

// Command 返回 notice 命令，打印的是 service 返回里的列表（Items）：
//
//	notice outbox [--all]               打印发件箱里还没发到队列的还书事件，--all 时也打印已经发出的（最近的 100 条）
//	notice subscriptions [--book <id>]  打印订阅：status、attempts、last_error 看发送情况
//	notice list [--reader <id>]         打印已发出的通知
//
// 分租户时模块在 module.go 里用 idb.Flags 加上 --tenant-id <租户 ID>。
// 帮助文字用 lctx 翻译，见 book 的 Command。
func Command(lctx context.Context, svc func() *service.NoticeService) *cobra.Command {
	cmd := &cobra.Command{Use: "notice", Short: mlang.T(lctx, "Inspect book-available notices")}

	var all bool
	outbox := &cobra.Command{
		Use:   "outbox",
		Short: mlang.T(lctx, "Print the return events not yet sent to the queue"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().ListOutbox(ctx, &service.ListOutboxRequest{All: all})
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply.Items)
		},
	}

	outbox.Flags().BoolVar(&all, "all", false, mlang.T(lctx, "also print the events already sent, the latest 100; sent_at is when each was sent"))

	var bookID uint64
	subs := &cobra.Command{
		Use:   "subscriptions",
		Short: mlang.T(lctx, "Print subscriptions with their send status"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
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
	subs.Flags().Uint64Var(&bookID, "book", 0, mlang.T(lctx, "only subscriptions to this book"))

	var readerID uint64
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print the notices sent"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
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
	list.Flags().Uint64Var(&readerID, "reader", 0, mlang.T(lctx, "only notices to this reader"))

	cmd.AddCommand(outbox, subs, list)
	return cmd
}
