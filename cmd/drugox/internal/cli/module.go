package cli

import (
	"context"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// moduleCommand 返回 module 命令，下面挂 new、resource、consumer 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助，
// 子命令写错时和根命令一样报错并提示相近的命令；敲旧的 drugox make 时根命令会建议 module。
func moduleCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:        "module",
		Short:      mlang.T(ctx, "Manage the modules of the current project"),
		SuggestFor: []string{"make"},
		Args:       clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(moduleNewCommand(ctx, version), moduleResourceCommand(ctx, version), moduleConsumerCommand(ctx, version))
	return cmd
}
