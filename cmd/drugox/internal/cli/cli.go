// Package cli 实现 drugox 命令行：profile、new、module new、migrate new、lang、version。
//
// 命令只负责解析参数和打印提示，生成逻辑写成可单独测试的函数：
// generate.go 复制、渲染、写文件，rename.go 名字的词形和替换规则。
//
// 命令行显示的文字（帮助、输出和自己的错误信息）都写成 mlang.T 里的英文原文，
// 用 translations/<语言>.toml 翻译。语言在构建命令之前由 selectLanguage 决定。
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"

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
	return execute(args, stdout, stderr, Version(), defaultLangEnv())
}

// execute 同 Run，drugox 的版本和语言环境由调用方传入。
func execute(args []string, stdout, stderr io.Writer, version string, env langEnv) int {
	sel := selectLanguage(args, env)
	ctx, err := newLangContext(sel.Lang)
	if err != nil {
		fmt.Fprintln(stderr, "Error: load translations:", err)
		return 1
	}
	if err := langProblems(ctx, stderr, sel); err != nil {
		printError(ctx, stderr, err)
		return 1
	}
	root := newRootCommand(ctx, version, sel, env)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	if err := root.ExecuteContext(ctx); err != nil {
		printError(ctx, stderr, err)
		return 1
	}
	return 0
}

// printError 把 err 作为命令行的错误写到 w。
func printError(ctx context.Context, w io.Writer, err error) {
	fmt.Fprintln(w, mlang.T(ctx, "Error: {{.Err}}", map[string]any{"Err": err}))
}

// langProblems 报告 selectLanguage 发现的问题：--lang 不支持时返回错误，其余的写成警告输出到 w。
func langProblems(ctx context.Context, w io.Writer, sel langSelection) error {
	warn := func(msg string) { fmt.Fprintln(w, mlang.T(ctx, "Warning: {{.Msg}}", map[string]any{"Msg": msg})) }
	if sel.BadEnv != "" {
		warn(mlang.T(ctx, "ignoring {{.Var}}={{.Value}}: unsupported language; supported: {{.Supported}}",
			map[string]any{"Var": langEnvVar, "Value": sel.BadEnv, "Supported": supportedList()}))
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

// supportedList 返回提示里用的支持语言列表，如 "en, zh-CN"。
func supportedList() string { return strings.Join(supportedLanguages, ", ") }

// newRootCommand 返回 drugox 的根命令。帮助和提示用 ctx 翻译，ctx 也要传给 ExecuteContext。
// version 是 drugox 自己的版本（见 Version），drugox new 默认把它写进新项目的 go.mod；
// sel、env 给 lang 命令用。
func newRootCommand(ctx context.Context, version string, sel langSelection, env langEnv) *cobra.Command {
	root := &cobra.Command{
		Use:   "drugox",
		Short: mlang.T(ctx, "drugox scaffold: generate projects and modules"),
		Long: mlang.T(ctx, `drugox is the command line of the drugox scaffold:
  drugox profile [list]         list available project profiles
  drugox new <dir>              generate a new project from an embedded profile (project template)
  drugox module new <name>      generate a new module from the profile's template module in a project
  drugox migrate new <module> <name>
                                create migration files in a project's migrations directory
  drugox lang                   show or set the language of drugox
  drugox version                print the version`),
		// 设成可运行的命令，未知命令才会报翻译过的错误，而不是 cobra 自己的错误。
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return unknownCommand(ctx, cmd, args[0])
		},
		SilenceUsage:      true,
		SilenceErrors:     true,
		CompletionOptions: cobra.CompletionOptions{HiddenDefaultCmd: true},
	}
	root.PersistentFlags().String("lang", "", mlang.T(ctx, "language of the output, such as en or zh-CN (default: the system language)"))
	listing, listErr := profileListing(ctx)
	root.AddCommand(
		profileCommand(ctx, listing, listErr),
		newCommand(ctx, version, listing),
		moduleCommand(ctx),
		migrateCommand(ctx),
		langCommand(ctx, sel, env),
		versionCommand(ctx, version),
	)
	localizeHelp(ctx, root)
	return root
}

// versionCommand 返回 version 命令：打印 drugox 的版本、Go 版本和平台。
func versionCommand(ctx context.Context, version string) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: mlang.T(ctx, "Print the drugox version"),
		Args:  noArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			_, err := fmt.Fprintf(cmd.OutOrStdout(), "drugox %s (%s %s/%s)\n", version, runtime.Version(), runtime.GOOS, runtime.GOARCH)
			return err
		},
	}
}

// uiError 是给用户看的错误：Error 返回已翻译的 msg，Unwrap 返回 err，errors.Is、errors.As 仍能找到原因。
type uiError struct {
	msg string
	err error
}

func (e *uiError) Error() string { return e.msg }
func (e *uiError) Unwrap() error { return e.err }

// wrapError 返回消息是已翻译的 msg、包装 err（可以为 nil）的错误。
func wrapError(msg string, err error) error { return &uiError{msg: msg, err: err} }

// exactArgs 同 cobra.ExactArgs(n)，错误信息经过翻译。
func exactArgs(ctx context.Context, n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == n {
			return nil
		}
		return errors.New(mlang.FormatPlural(ctx, n,
			"{{.Command}} takes {{.Count}} argument, got {{.Got}}",
			"{{.Command}} takes {{.Count}} arguments, got {{.Got}}",
			map[string]any{"Command": cmd.CommandPath(), "Got": len(args)}))
	}
}

// noArgs 同 cobra.NoArgs，错误信息经过翻译。
func noArgs(ctx context.Context) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return unknownCommand(ctx, cmd, args[0])
	}
}

// unknownCommand 返回 cmd 下未知子命令 name 的错误，和 cobra 一样附上相近命令的建议。
func unknownCommand(ctx context.Context, cmd *cobra.Command, name string) error {
	msg := mlang.T(ctx, `unknown command "{{.Name}}" for "{{.Command}}"`, map[string]any{"Name": name, "Command": cmd.CommandPath()})
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra 的默认值，它只在自己的报错路径里设置
	}
	if s := cmd.SuggestionsFor(name); len(s) > 0 {
		msg += "\n\n" + mlang.T(ctx, "Did you mean this?") + "\n\t" + strings.Join(s, "\n\t")
	}
	return errors.New(msg)
}

// localizeHelp 翻译 cobra 自己加的帮助文字：用法模板、help 命令和 root 下每个命令的 --help 参数。
func localizeHelp(ctx context.Context, root *cobra.Command) {
	root.SetUsageTemplate(usageTemplate(ctx))
	root.InitDefaultHelpCmd()
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		if c.Name() == "help" && c.HasParent() {
			c.Short = mlang.T(ctx, "Help about any command")
			c.Long = mlang.T(ctx, "Help provides help for any command in the application.\nSimply type {{.Command}} help [path to command] for full details.",
				map[string]any{"Command": root.Name()})
		}
		c.InitDefaultHelpFlag()
		c.Flags().Lookup("help").Usage = mlang.T(ctx, "help for {{.Command}}", map[string]any{"Command": c.Name()})
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
}

// usageTemplate 返回标题翻译过的 cobra 默认用法模板。
func usageTemplate(ctx context.Context) string {
	return mlang.T(ctx, "Usage:") + `{{if .Runnable}}
  {{.UseLine}}{{end}}{{if .HasAvailableSubCommands}}
  {{.CommandPath}} [command]{{end}}{{if gt (len .Aliases) 0}}

` + mlang.T(ctx, "Aliases:") + `
  {{.NameAndAliases}}{{end}}{{if .HasExample}}

` + mlang.T(ctx, "Examples:") + `
{{.Example}}{{end}}{{if .HasAvailableSubCommands}}{{$cmds := .Commands}}{{if eq (len .Groups) 0}}

` + mlang.T(ctx, "Available Commands:") + `{{range $cmds}}{{if (or .IsAvailableCommand (eq .Name "help"))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{else}}{{range $group := .Groups}}

{{.Title}}{{range $cmds}}{{if (and (eq .GroupID $group.ID) (or .IsAvailableCommand (eq .Name "help")))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{if not .AllChildCommandsHaveGroup}}

` + mlang.T(ctx, "Additional Commands:") + `{{range $cmds}}{{if (and (eq .GroupID "") (or .IsAvailableCommand (eq .Name "help")))}}
  {{rpad .Name .NamePadding }} {{.Short}}{{end}}{{end}}{{end}}{{end}}{{end}}{{if .HasAvailableLocalFlags}}

` + mlang.T(ctx, "Flags:") + `
{{.LocalFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasAvailableInheritedFlags}}

` + mlang.T(ctx, "Global Flags:") + `
{{.InheritedFlags.FlagUsages | trimTrailingWhitespaces}}{{end}}{{if .HasHelpSubCommands}}

` + mlang.T(ctx, "Additional help topics:") + `{{range .Commands}}{{if .IsAdditionalHelpTopicCommand}}
  {{rpad .CommandPath .CommandPathPadding}} {{.Short}}{{end}}{{end}}{{end}}{{if .HasAvailableSubCommands}}

` + mlang.T(ctx, `Use "{{.Command}} [command] --help" for more information about a command.`,
		// 占位符替换后正好是 cobra 模板里的字段。
		map[string]any{"Command": "{{.CommandPath}}"}) + `{{end}}
`
}
