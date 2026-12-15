package entry

import (
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	bookentry "github.com/qq1060656096/drugox/templates/project/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/service"
)

// Command 返回 lending 命令：
//
//	lending reader add --name <name>                       登记读者，打印 JSON
//	lending policy show                                    打印本馆的借阅规则
//	lending policy set --max-loans 5 --loan-days 30        修改借阅规则
//
// 多租户项目还要加 --tenant <租户 ID>。借书、还书用 HTTP 接口。
func Command(svc func() *service.LendingService) *cobra.Command {
	cmd := &cobra.Command{Use: "lending", Short: "Manage readers and the lending policy"}
	bizdb.Flags(cmd)

	reader := &cobra.Command{Use: "reader", Short: "Manage readers"}
	var in service.ReaderInput
	add := &cobra.Command{
		Use:   "add",
		Short: "Register a reader and print it as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().CreateReader(ctx, in)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}
	add.Flags().StringVar(&in.Name, "name", "", "reader name, at most 100 characters")
	reader.AddCommand(add)

	policy := &cobra.Command{Use: "policy", Short: "Show or change the lending policy"}
	show := &cobra.Command{
		Use:   "show",
		Short: "Print the lending policy as JSON",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().Policy(ctx)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}
	var p service.PolicyInput
	set := &cobra.Command{
		Use:   "set",
		Short: "Change the lending policy; existing loans keep their due dates",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, err := bizdb.CommandContext(cmd)
			if err != nil {
				return err
			}
			out, err := svc().SetPolicy(ctx, p)
			if err != nil {
				return bookentry.CommandError(ctx, err)
			}
			return bookentry.PrintJSON(cmd, out)
		},
	}
	set.Flags().IntVar(&p.MaxLoans, "max-loans", 0, "books a reader may have at a time, 1 to 100")
	set.Flags().IntVar(&p.LoanDays, "loan-days", 0, "loan period in days, 1 to 365")
	_ = set.MarkFlagRequired("max-loans")
	_ = set.MarkFlagRequired("loan-days")
	policy.AddCommand(show, set)

	cmd.AddCommand(reader, policy)
	return cmd
}
