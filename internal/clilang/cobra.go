package clilang

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/qq1060656096/drugox/mlang"
)

// uiError 是给用户看的错误：Error 返回已翻译的 msg，Unwrap 返回 err，errors.Is、errors.As 仍能找到原因。
type uiError struct {
	msg string
	err error
}

// Error 返回翻译后的命令行错误提示。
func (e *uiError) Error() string { return e.msg }

// Unwrap 返回原始错误，供调用方判断错误类型。
func (e *uiError) Unwrap() error { return e.err }

// WrapError 返回消息是已翻译的 msg、包装 err（可以为 nil）的错误。
func WrapError(msg string, err error) error { return &uiError{msg: msg, err: err} }

// ExactArgs 同 cobra.ExactArgs(n)，错误信息经过翻译，后面附上命令的用法行，说明各个参数是什么。
func ExactArgs(ctx context.Context, n int) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == n {
			return nil
		}
		return errors.New(mlang.FormatPlural(ctx, n,
			"{{.Command}} takes {{.Count}} argument, got {{.Got}}",
			"{{.Command}} takes {{.Count}} arguments, got {{.Got}}",
			map[string]any{"Command": cmd.CommandPath(), "Got": len(args)}) +
			"\n\n" + mlang.T(ctx, "Usage:") + "\n  " + cmd.UseLine())
	}
}

// NoArgs 同 cobra.NoArgs，错误信息经过翻译。
func NoArgs(ctx context.Context) cobra.PositionalArgs {
	return func(cmd *cobra.Command, args []string) error {
		if len(args) == 0 {
			return nil
		}
		return UnknownCommand(ctx, cmd, args[0])
	}
}

// UnknownCommand 返回 cmd 下未知子命令 name 的错误，和 cobra 一样附上相近命令的建议。
func UnknownCommand(ctx context.Context, cmd *cobra.Command, name string) error {
	msg := mlang.T(ctx, `unknown command "{{.Name}}" for "{{.Command}}"`, map[string]any{"Name": name, "Command": cmd.CommandPath()})
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = 2 // cobra 的默认值，它只在自己的报错路径里设置
	}
	if s := cmd.SuggestionsFor(name); len(s) > 0 {
		msg += "\n\n" + mlang.T(ctx, "Did you mean this?") + "\n\t" + strings.Join(s, "\n\t")
	}
	return errors.New(msg)
}

// Execute 同 root.Execute()，另外让指向不存在的命令的帮助报错。cobra 先处理帮助再检查参数，
// 命令不存在时（如应用裁剪掉的 serve、拼错的命令）会显示上一级命令的帮助、退出码 0，脚本会以为命令存在。
// 报错的情况：
//
//   - 带 --help 的未知命令，如 tool serve --help 里 serve 不存在；
//   - 没有 Run 的分组命令后面跟了未知的子命令，如 tool queue bogus；
//   - help 命令后面跟了未知的命令，如 tool help serve。
//
// 参数解析的错误（未知参数、缺少参数值、参数值不对）也用 ctx 翻译，见 flagError。
//
// ctx 只用来翻译错误；执行时的 context 是 root 自己的（SetContext 设置，没有设置时是 context.Background()）。
// 要在 LocalizeHelp 之后调用。
func Execute(ctx context.Context, root *cobra.Command) error {
	root.SetFlagErrorFunc(func(c *cobra.Command, err error) error { return flagError(ctx, c, err) })
	var helpErr error
	show := root.HelpFunc()
	root.SetHelpFunc(func(c *cobra.Command, args []string) {
		// 走到这里时 c 的参数已经解析完，Flags().Args() 是命令路径之后的位置参数
		if err := checkHelpArgs(ctx, c, c.Flags().Args()); err != nil {
			helpErr = err
			return
		}
		show(c, args)
	})
	for _, c := range root.Commands() {
		if c.Name() == "help" {
			// cobra 的 help 命令找不到命令时显示根命令的帮助、退出码 0；RunE 优先于它的 Run
			c.RunE = func(c *cobra.Command, args []string) error {
				target, rest, err := c.Root().Find(args)
				if err != nil {
					return err
				}
				if err := checkHelpArgs(ctx, target, rest); err != nil {
					return err
				}
				target.InitDefaultHelpFlag()
				return target.Help()
			}
		}
	}
	if err := root.Execute(); err != nil {
		return err
	}
	return helpErr
}

// flagError 翻译命令 c 解析参数的错误 err，英文原文和 pflag 的一样；参数值不对时原因（如 strconv 的错误）不翻译。
// 未知的长参数和 c 的某个参数拼写相近时，附上建议，写法同 UnknownCommand。不认识的错误原样返回。
func flagError(ctx context.Context, c *cobra.Command, err error) error {
	var msg string
	if e, ok := errors.AsType[*pflag.NotExistError](err); ok {
		if group := e.GetSpecifiedShortnames(); group != "" {
			msg = mlang.T(ctx, "unknown shorthand flag: {{.Flag}} in -{{.Group}}",
				map[string]any{"Flag": shorthand(e.GetSpecifiedName()), "Group": group})
		} else {
			msg = mlang.T(ctx, "unknown flag: --{{.Flag}}", map[string]any{"Flag": e.GetSpecifiedName()})
			if s := flagSuggestions(c, e.GetSpecifiedName()); len(s) > 0 {
				msg += "\n\n" + mlang.T(ctx, "Did you mean this?") + "\n\t" + strings.Join(s, "\n\t")
			}
		}
	} else if e, ok := errors.AsType[*pflag.ValueRequiredError](err); ok {
		if group := e.GetSpecifiedShortnames(); group != "" {
			msg = mlang.T(ctx, "flag needs an argument: {{.Flag}} in -{{.Group}}",
				map[string]any{"Flag": shorthand(e.GetSpecifiedName()), "Group": group})
		} else {
			msg = mlang.T(ctx, "flag needs an argument: --{{.Flag}}", map[string]any{"Flag": e.GetSpecifiedName()})
		}
	} else if e, ok := errors.AsType[*pflag.InvalidValueError](err); ok {
		name := "--" + e.GetFlag().Name
		if s := e.GetFlag().Shorthand; s != "" {
			name = "-" + s + ", " + name
		}
		msg = mlang.T(ctx, "invalid argument {{.Value}} for {{.Flag}} flag: {{.Err}}",
			map[string]any{"Value": strconv.Quote(e.GetValue()), "Flag": strconv.Quote(name), "Err": e.Unwrap()})
	} else if e, ok := errors.AsType[*pflag.InvalidSyntaxError](err); ok {
		msg = mlang.T(ctx, "bad flag syntax: {{.Flag}}", map[string]any{"Flag": e.GetSpecifiedFlag()})
	} else {
		return err
	}
	return WrapError(msg, err)
}

// flagSuggestions 返回命令 c 的参数里和 name 相近的，写成 --名字：编辑距离不超过 2（不分大小写），
// 或者以 name 开头（name 至少 2 个字符）。隐藏的参数不算。
func flagSuggestions(c *cobra.Command, name string) []string {
	typed := strings.ToLower(name)
	var s []string
	c.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Hidden {
			return
		}
		if editDistance(typed, strings.ToLower(f.Name)) <= 2 || (len(typed) >= 2 && strings.HasPrefix(f.Name, typed)) {
			s = append(s, "--"+f.Name)
		}
	})
	return s
}

// editDistance 返回 a、b 之间的编辑距离（Levenshtein），按字节算。
func editDistance(a, b string) int {
	prev := make([]int, len(b)+1)
	cur := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(b)]
}

// shorthand 返回短参数名 name（一个字符）加上单引号的写法，同 pflag 错误里的 %q。
func shorthand(name string) string {
	r, _ := utf8.DecodeRuneInString(name)
	return strconv.QuoteRune(r)
}

// checkHelpArgs 检查要显示帮助的命令 c 后面的位置参数 args：有子命令时 args[0] 是未知命令，
// 没有子命令时按 c 自己的参数规则检查。没有位置参数时不检查，如 tool get --help 不要求先给出参数。
func checkHelpArgs(ctx context.Context, c *cobra.Command, args []string) error {
	if len(args) == 0 {
		return nil
	}
	if c.HasSubCommands() {
		return UnknownCommand(ctx, c, args[0])
	}
	return c.ValidateArgs(args)
}

// LocalizeHelp 翻译 cobra 自己加的帮助文字：用法模板、help 命令和 root 下每个命令的 --help 参数。
// 要在 root 的子命令都加完之后调用。
func LocalizeHelp(ctx context.Context, root *cobra.Command) {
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
