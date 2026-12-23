package entry

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	bookentry "github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/lending/service"
)

// Command 返回 lending 命令：
//
//	lending reader add --name <name>                       登记读者，打印 JSON
//	lending policy show                                    打印本馆的借阅规则
//	lending policy set --max-loans 5 --loan-days 30        修改借阅规则
//
// 分租户时模块在 module.go 里用 idb.Flags 加上 --tenant-id <租户 ID>。借书、还书用 HTTP 接口。
// 帮助文字用 lctx 翻译，见 book 的 Command。
func Command(lctx context.Context, svc func() *service.LendingService) *cobra.Command {
	cmd := &cobra.Command{Use: "lending", Short: mlang.T(lctx, "Manage readers and the lending policy")}

	reader := &cobra.Command{Use: "reader", Short: mlang.T(lctx, "Manage readers")}
	var readerReq service.CreateReaderRequest
	add := &cobra.Command{
		Use:   "add",
		Short: mlang.T(lctx, "Register a reader and print it as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().CreateReader(ctx, &readerReq)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply)
		},
	}
	add.Flags().StringVar(&readerReq.Name, "name", "", mlang.T(lctx, "reader name, at most 100 characters"))
	reader.AddCommand(add)

	policy := &cobra.Command{Use: "policy", Short: mlang.T(lctx, "Show or change the lending policy")}
	show := &cobra.Command{
		Use:   "show",
		Short: mlang.T(lctx, "Print the lending policy as JSON"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().GetPolicy(ctx, &service.GetPolicyRequest{})
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply)
		},
	}
	var policyReq service.UpdatePolicyRequest
	set := &cobra.Command{
		Use:   "set",
		Short: mlang.T(lctx, "Change the lending policy; existing loans keep their due dates"),
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := idb.CommandContext(cmd)
			if err != nil {
				return err
			}
			reply, err := svc().UpdatePolicy(ctx, &policyReq)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, reply)
		},
	}
	set.Flags().IntVar(&policyReq.MaxLoans, "max-loans", 0, mlang.T(lctx, "books a reader may have at a time, 1 to 100"))
	set.Flags().IntVar(&policyReq.LoanDays, "loan-days", 0, mlang.T(lctx, "loan period in days, 1 to 365"))
	_ = set.MarkFlagRequired("max-loans")
	_ = set.MarkFlagRequired("loan-days")
	policy.AddCommand(show, set)

	cmd.AddCommand(reader, policy)
	return cmd
}
