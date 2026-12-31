package entry

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"

	bookentry "github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/notice/service"
)

// Command 返回 notice 命令，默认只打印列表，指定分页参数时还打印总数和是否有下一页：
//
//	notice outbox [--all] [--page <n>] [--size <n>]  打印待发事件，--all 时包含已发送的
//	notice outbox --status              查看当前库的待发、失败条数和最长等待时间
//	notice subscriptions [--book <id>]  打印订阅：status、attempts、last_error 看发送情况
//	notice list [--reader <id>]         打印已发出的通知
//
// 分租户时模块在 module.go 里用 idb.Flags 加上 --tenant-id <租户 ID>。
// 帮助文字用 lctx 翻译，见 book 的 Command。
func Command(lctx context.Context, commandContext func(*cobra.Command) (context.Context, error), svc func() *service.NoticeService) *cobra.Command {
	cmd := &cobra.Command{Use: "notice", Short: mlang.T(lctx, "Inspect book-available notices")}

	var in service.ListOutboxInput
	var status bool
	outbox := &cobra.Command{
		Use:   "outbox",
		Short: mlang.T(lctx, "Print the return events not yet sent to the queue"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := commandContext(cmd)
			if err != nil {
				return err
			}
			if status {
				out, err := svc().OutboxStatus(ctx)
				if err != nil {
					return bookentry.CommandError(ctx, err)
				}
				return bookentry.PrintJSON(cmd, out)
			}
			out, err := svc().ListOutbox(ctx, &in)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			if cmd.Flags().Changed("page") || cmd.Flags().Changed("size") {
				return bookentry.PrintJSON(cmd, out)
			}
			if out.HasMore {
				cmd.PrintErrln(mlang.T(lctx, "Showing 100 of {{.Total}} events. Use --page 2 to see more.", map[string]any{"Total": out.Total}))
			}
			return bookentry.PrintJSON(cmd, out.Items)
		},
	}

	outbox.Flags().BoolVar(&in.All, "all", false, mlang.T(lctx, "include sent events, starting with the latest page"))
	outbox.Flags().BoolVar(&status, "status", false, mlang.T(lctx, "show pending count, failed count and oldest pending age"))
	outbox.Flags().IntVar(&in.Page, "page", 0, mlang.T(lctx, "page number, 1 to 1000000; include total and has_more"))
	outbox.Flags().IntVar(&in.Size, "size", 0, mlang.T(lctx, "events per page, 1 to 100; default 100"))
	for _, name := range []string{"all", "page", "size"} {
		outbox.MarkFlagsMutuallyExclusive("status", name)
	}

	var bookID uint64
	subs := &cobra.Command{
		Use:   "subscriptions",
		Short: mlang.T(lctx, "Print subscriptions with their send status"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := commandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().ListSubscription(ctx, bookID)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out.Items)
		},
	}
	subs.Flags().Uint64Var(&bookID, "book", 0, mlang.T(lctx, "only subscriptions to this book"))

	var readerID uint64
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "Print the notices sent"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := commandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().ListNotification(ctx, readerID)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out.Items)
		},
	}
	list.Flags().Uint64Var(&readerID, "reader", 0, mlang.T(lctx, "only notices to this reader"))

	cmd.AddCommand(outbox, subs, list)
	return cmd
}
