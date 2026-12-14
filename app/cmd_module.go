package app

import (
	"context"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// moduleCommand 返回 module 命令及其子命令。commands[i] 是 modules[i] 加到根命令下的命令名，
// 由 Command 在挂模块命令时填入，执行 list 时才读取。
func moduleCommand(lctx context.Context, modules []Module, commands [][]string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "module",
		Short: mlang.T(lctx, "Inspect the registered modules"),
	}
	cmd.AddCommand(&cobra.Command{
		Use:   "list",
		Short: mlang.T(lctx, "List the registered modules in registration order"),
		Long: mlang.T(lctx, "List the modules passed to Main in registration order, which is the order of Boot and Routes.\n"+
			"For each module print its name, the modules it requires, what it provides\n"+
			"(translations, boot, routes, jobs, consumers, shutdown) and the commands it adds.\n"+
			"Then check the modules like New does (names and Requires) and fail if they are invalid.\n"+
			"It does not read the configuration."),
		Args: clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(modules) == 0 {
				fmt.Fprintln(cmd.ErrOrStderr(), mlang.T(lctx, "no modules registered"))
				return nil
			}
			if err := writeModules(cmd.OutOrStdout(), modules, commands); err != nil {
				return err
			}
			return validateModules(modules)
		},
	})
	return cmd
}

// writeModules 把模块列表按注册顺序写成对齐的表格，空的列写 "-"。
func writeModules(w io.Writer, modules []Module, commands [][]string) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "NAME\tREQUIRES\tPROVIDES\tCOMMANDS")
	for i, m := range modules {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", m.Name, joinOrDash(m.Requires), joinOrDash(provides(m)), joinOrDash(commands[i]))
	}
	return tw.Flush()
}

// provides 返回模块提供的部分，按生命周期里用到的顺序：New 加载翻译，Boot，Routes，Boot 之后执行的任务、运行的消费者，Shutdown。
func provides(m Module) []string {
	var p []string
	if m.Translations != nil {
		p = append(p, "translations")
	}
	if m.Boot != nil {
		p = append(p, "boot")
	}
	if m.Routes != nil {
		p = append(p, "routes")
	}
	if m.Jobs != nil {
		p = append(p, "jobs")
	}
	if m.Consumers != nil {
		p = append(p, "consumers")
	}
	if m.Shutdown != nil {
		p = append(p, "shutdown")
	}
	return p
}

// joinOrDash 用 ", " 连接 s，s 为空时返回 "-"。
func joinOrDash(s []string) string {
	if len(s) == 0 {
		return "-"
	}
	return strings.Join(s, ", ")
}
