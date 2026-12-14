package cli

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// profileCommand 返回 profile 命令，不指定子命令时默认执行 list。
func profileCommand(ctx context.Context, listing string, listErr error) *cobra.Command {
	list := &cobra.Command{
		Use:   "list",
		Short: mlang.T(ctx, "List available project profiles"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if listErr != nil {
				return listErr
			}
			_, err := io.WriteString(cmd.OutOrStdout(), listing)
			return err
		},
	}
	cmd := &cobra.Command{
		Use:   "profile",
		Short: list.Short,
		Long:  mlang.T(ctx, "List the profiles available for drugox new. Running drugox profile without a subcommand is equivalent to drugox profile list."),
		Args:  clilang.NoArgs(ctx),
		RunE:  list.RunE,
	}
	cmd.AddCommand(list)
	return cmd
}

// profileListing 生成 profile 和 new --help 共用的列表。读取失败时，帮助里显示错误，profile 命令则返回错误。
func profileListing(ctx context.Context) (string, error) {
	var b strings.Builder
	fmt.Fprintln(&b, mlang.T(ctx, "Available profiles:"))
	list, err := listProfiles()
	if err != nil {
		fmt.Fprintln(&b, "  "+err.Error())
		return b.String(), err
	}
	for _, p := range list {
		fmt.Fprintf(&b, "  %-10s %s\n", p.Name, profileDescription(ctx, p.Description))
	}
	return b.String(), nil
}
