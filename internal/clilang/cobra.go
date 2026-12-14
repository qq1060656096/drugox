package clilang

import (
	"context"
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/mlang"
)

// uiError 是给用户看的错误：Error 返回已翻译的 msg，Unwrap 返回 err，errors.Is、errors.As 仍能找到原因。
type uiError struct {
	msg string
	err error
}

func (e *uiError) Error() string { return e.msg }
func (e *uiError) Unwrap() error { return e.err }

// WrapError 返回消息是已翻译的 msg、包装 err（可以为 nil）的错误。
func WrapError(msg string, err error) error { return &uiError{msg: msg, err: err} }

// ExactArgs 同 cobra.ExactArgs(n)，错误信息经过翻译。
func ExactArgs(ctx context.Context, n int) cobra.PositionalArgs {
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
