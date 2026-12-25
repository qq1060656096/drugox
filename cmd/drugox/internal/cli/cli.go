// Package cli 实现 drugox 命令行：new、profile、module new、module resource add、migrate new、lang、version。
//
// 命令只负责解析参数和打印提示，生成逻辑写成可单独测试的函数：
// generate.go 按构建标签挑文件、渲染模板、挑迁移，register.go 在 main.go 里注册模块，
// rename.go 名字的词形和替换规则，stack.go 项目的运行能力和 .drugox.yaml，profile.go 能选的 profile。
// 各个 profile 和模块样板在 templates 包里。
//
// 命令行显示的文字（帮助、输出和自己的错误信息）都写成 mlang.T 里的英文原文，
// 用 translations/<语言>.toml 翻译。语言在构建命令之前由 clilang.Select 决定；
// 语言的选择和 cobra 帮助文字的翻译在 internal/clilang 包里，应用自带的命令也用它。
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// drugoxPath 是 drugox 的 module 路径，新项目的 go.mod 依赖它。
const drugoxPath = "github.com/qq1060656096/drugox"

// readBuildInfo 读取本程序的构建信息，测试里换掉它来模拟没有构建信息或没有版本号的构建。
var readBuildInfo = debug.ReadBuildInfo

// Version 返回 drugox 自己的版本：go install ...@v0.1.0 安装的是 v0.1.0；
// 在仓库里 go build 的是 (devel) 或带 +dirty 后缀的伪版本，见 resolveVersion。
func Version() string {
	if info, ok := readBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "(devel)"
}

// Run 用参数 args（不含程序名）运行 drugox 命令行，输出写到 stdout 和 stderr，返回退出码。
func Run(args []string, stdout, stderr io.Writer) int {
	return execute(args, stdout, stderr, Version(), clilang.DefaultEnv())
}

// execute 同 Run，drugox 的版本和语言环境由调用方传入。
func execute(args []string, stdout, stderr io.Writer, version string, env clilang.Env) int {
	sel := clilang.Select(args, env)
	ctx, err := newLangContext(sel.Lang)
	if err != nil {
		fmt.Fprintln(stderr, "Error: load translations:", err)
		return 1
	}
	if err := langProblems(ctx, stderr, sel); err != nil {
		printError(ctx, stderr, err)
		return 1
	}
	root := newRootCommand(ctx, version, sel, env, stdout, stderr)
	root.SetArgs(args)
	root.SetContext(ctx)
	// 帮助指向不存在的命令时报错，如 completion invalidshell、bogus --help，而不是显示上一级的帮助、退出码 0
	if err := clilang.Execute(ctx, root); err != nil {
		printError(ctx, stderr, err)
		return 1
	}
	return 0
}

// printError 把 err 作为命令行的错误写到 w。
func printError(ctx context.Context, w io.Writer, err error) {
	fmt.Fprintln(w, mlang.T(ctx, "Error: {{.Err}}", map[string]any{"Err": err}))
}

// langProblems 报告 clilang.Select 发现的问题：--lang 不支持时返回错误，其余的写成警告输出到 w。
func langProblems(ctx context.Context, w io.Writer, sel clilang.Selection) error {
	warn := func(msg string) { fmt.Fprintln(w, mlang.T(ctx, "Warning: {{.Msg}}", map[string]any{"Msg": msg})) }
	if sel.BadEnv != "" {
		warn(mlang.T(ctx, "ignoring {{.Var}}={{.Value}}: unsupported language; supported: {{.Supported}}",
			map[string]any{"Var": clilang.EnvVar, "Value": sel.BadEnv, "Supported": supportedList()}))
	}
	if sel.ConfigErr != nil {
		warn(mlang.T(ctx, "ignoring the saved default language: {{.Err}}", map[string]any{"Err": sel.ConfigErr}))
	}
	if sel.BadSaved != "" {
		warn(mlang.T(ctx, "ignoring the saved default language {{.Value}} in {{.Path}}: unsupported language; run drugox lang set to change it",
			map[string]any{"Value": sel.BadSaved, "Path": sel.ConfigPath}))
	}
	if sel.BadFlag != "" {
		return errors.New(mlang.T(ctx, `invalid --lang "{{.Value}}": unsupported language; supported: {{.Supported}}`,
			map[string]any{"Value": sel.BadFlag, "Supported": supportedList()}))
	}
	return nil
}

// newRootCommand 返回 drugox 的根命令。帮助和提示用 ctx 翻译，ctx 也是执行时的 context。
// version 是 drugox 自己的版本（见 Version），drugox new 默认把它写进新项目的 go.mod；
// sel、env 给 lang 命令用；stdout、stderr 是命令的输出，completion 命令创建时就要用到，所以在这里传入。
func newRootCommand(ctx context.Context, version string, sel clilang.Selection, env clilang.Env, stdout, stderr io.Writer) *cobra.Command {
	root := &cobra.Command{
		Use:   "drugox",
		Short: mlang.T(ctx, "drugox scaffold: generate projects and modules"),
		Long: mlang.T(ctx, `drugox is the command line of the drugox scaffold:
  drugox new <dir>              generate a new project from a profile, with the chosen capabilities
  drugox profile [list]         list the profiles
  drugox module new <name>      generate a new module in a project (run it in the project root)
  drugox module resource add <module> <resource>
                                add a table with create, read, update and delete to an existing module
  drugox module consumer add <module>
                                add the handling of a topic's messages to an existing module
  drugox migrate new <module> <name>
                                create migration files in a project's migrations directory
  drugox cache add <memory|redis>
                                add a cache to a project generated without one
  drugox queue add <database|kafka>
                                add a message queue to a project generated without one
  drugox lang                   show or set the language of drugox
  drugox completion <shell>     generate the shell completion script (bash, zsh, fish or powershell)
  drugox version                print the version (also drugox -v, drugox --version)`),
		// 设成可运行的命令，未知命令才会报翻译过的错误，而不是 cobra 自己的错误。
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) > 0 {
				return clilang.UnknownCommand(ctx, cmd, args[0])
			}
			if v, _ := cmd.Flags().GetBool("version"); v {
				return printVersion(cmd.OutOrStdout(), version)
			}
			return cmd.Help()
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().String("lang", "", mlang.T(ctx, "language of the output, such as en or zh-CN (default: the system language)"))
	// 只加在根命令上：drugox -v、drugox --version 和 drugox version 输出一样，子命令没有这个参数
	root.Flags().BoolP("version", "v", false, mlang.T(ctx, "print the version, same as drugox version"))
	root.AddCommand(
		newCommand(ctx, version),
		profileCommand(ctx),
		moduleCommand(ctx, version),
		migrateCommand(ctx),
		cacheCommand(ctx, version),
		queueCommand(ctx, version),
		langCommand(ctx, sel, env),
		versionCommand(ctx, version),
	)
	root.SetOut(stdout)
	root.SetErr(stderr)
	// cobra 在执行时才加 completion 命令，这里先加上，翻译它在命令列表里的说明；它的子命令的帮助是 cobra 的英文原文。
	// 各个 shell 的子命令创建时就取定了输出（OutOrStdout），所以要在 SetOut 之后加
	root.InitDefaultCompletionCmd()
	for _, c := range root.Commands() {
		if c.Name() == "completion" {
			c.Short = mlang.T(ctx, "Generate the autocompletion script for the specified shell")
		}
	}
	clilang.LocalizeHelp(ctx, root)
	return root
}

// versionCommand 返回 version 命令：打印 drugox 的版本、Go 版本和平台。根命令的 -v、--version 输出一样。
func versionCommand(ctx context.Context, version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: mlang.T(ctx, "Print the drugox version"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return printVersion(cmd.OutOrStdout(), version)
		},
	}
}

// printVersion 把 drugox 的版本、Go 版本和平台写到 w，一行。这一行不翻译：脚本会解析它。
func printVersion(w io.Writer, version string) error {
	_, err := fmt.Fprintf(w, "drugox %s (%s %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
	return err
}
