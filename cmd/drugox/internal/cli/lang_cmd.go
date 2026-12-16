package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// langCommand 返回 lang 命令：显示命令行的语言，下面挂 set、unset 子命令。
// sel 是本次运行选出的语言，env 是选择时读取的环境。
func langCommand(ctx context.Context, sel clilang.Selection, env clilang.Env) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "lang",
		Short: mlang.T(ctx, "Show or set the language of drugox"),
		Long: mlang.T(ctx, `Show the language of drugox and where it comes from.

The language is the first one set of:
  1. the --lang flag, for one command
  2. the {{.Var}} environment variable
  3. the default language saved with drugox lang set
  4. the system language: LC_ALL, LC_MESSAGES or LANG, then the OS language settings on macOS and Windows
  5. English

Supported languages: {{.Supported}}`, map[string]any{"Var": clilang.EnvVar, "Supported": supportedList()}),
		Example: `  drugox lang
  drugox lang set zh-CN
  drugox lang unset
  drugox new myshop --lang en`,
		Args: clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return showLang(ctx, cmd, sel)
		},
	}
	cmd.AddCommand(langSetCommand(ctx, env), langUnsetCommand(ctx, env))
	return cmd
}

// showLang 打印当前使用的语言和它的来源、保存的默认语言、支持的语言。
func showLang(ctx context.Context, cmd *cobra.Command, sel clilang.Selection) error {
	out := cmd.OutOrStdout()
	var from string
	switch sel.Source {
	case clilang.SourceFlag:
		from = mlang.T(ctx, "the --lang flag")
	case clilang.SourceEnv:
		from = mlang.T(ctx, "the {{.Var}} environment variable", map[string]any{"Var": clilang.EnvVar})
	case clilang.SourceSaved:
		from = mlang.T(ctx, "the saved default language")
	case clilang.SourceSystem:
		from = mlang.T(ctx, "the system language")
	default:
		from = mlang.T(ctx, "no language is set or detected")
	}
	fmt.Fprintln(out, mlang.T(ctx, "Language: {{.Lang}} ({{.From}})", map[string]any{"Lang": sel.Lang, "From": from}))
	if sel.Saved != "" {
		fmt.Fprintln(out, mlang.T(ctx, "Saved default: {{.Lang}} (in {{.Path}})", map[string]any{"Lang": sel.Saved, "Path": sel.ConfigPath}))
	} else {
		fmt.Fprintln(out, mlang.T(ctx, "Saved default: none"))
	}
	fmt.Fprintln(out, mlang.T(ctx, "Supported: {{.Supported}}", map[string]any{"Supported": supportedList()}))
	return nil
}

// langSetCommand 返回 lang set 命令：把默认语言保存到用户配置文件。
func langSetCommand(ctx context.Context, env clilang.Env) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "set " + mlang.T(ctx, "<lang>"),
		Short: mlang.T(ctx, "Save the default language of drugox"),
		Long: mlang.T(ctx, `Save <lang> as the default language of drugox in the user config file, used instead of the
system language. The --lang flag and the {{.Var}} environment variable still take precedence.

Supported languages: {{.Supported}}`, map[string]any{"Var": clilang.EnvVar, "Supported": supportedList()}),
		Args: clilang.ExactArgs(ctx, 1),
		RunE: func(cmd *cobra.Command, args []string) error {
			lang, ok := clilang.Match(args[0])
			if !ok {
				return errors.New(mlang.T(ctx, `unsupported language "{{.Value}}"; supported: {{.Supported}}`,
					map[string]any{"Value": args[0], "Supported": supportedList()}))
			}
			path, err := env.ConfigPath()
			if err != nil {
				return clilang.WrapError(mlang.T(ctx, "cannot find the user config directory: {{.Err}}", map[string]any{"Err": err}), err)
			}
			cfg, err := clilang.ReadUserConfig(path)
			if err != nil {
				return err
			}
			out := cmd.OutOrStdout()
			vars := map[string]any{"Lang": lang, "Path": path}
			if dryRun {
				fmt.Fprintln(out, mlang.T(ctx, "Would save the default language {{.Lang}} in {{.Path}}", vars))
			} else {
				cfg.Lang = lang
				if err := clilang.WriteUserConfig(path, cfg); err != nil {
					return err
				}
				fmt.Fprintln(out, mlang.T(ctx, "Saved the default language {{.Lang}} in {{.Path}}", vars))
			}
			if v := env.Getenv(clilang.EnvVar); v != "" {
				fmt.Fprintln(out, mlang.T(ctx, "Note: {{.Var}}={{.Value}} is set and takes precedence", map[string]any{"Var": clilang.EnvVar, "Value": v}))
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, mlang.T(ctx, "change nothing: print what would be saved"))
	return cmd
}

// langUnsetCommand 返回 lang unset 命令：删除保存的默认语言。
func langUnsetCommand(ctx context.Context, env clilang.Env) *cobra.Command {
	var dryRun bool
	cmd := &cobra.Command{
		Use:   "unset",
		Short: mlang.T(ctx, "Remove the saved default language and follow the system language"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			path, err := env.ConfigPath()
			if err != nil {
				return clilang.WrapError(mlang.T(ctx, "cannot find the user config directory: {{.Err}}", map[string]any{"Err": err}), err)
			}
			// 重新读一次文件：文件坏了时启动阶段只给了警告，unset 正是修复它的办法。
			cfg, err := clilang.ReadUserConfig(path)
			if err != nil {
				cfg = clilang.UserConfig{}
			} else if cfg.Lang == "" {
				fmt.Fprintln(out, mlang.T(ctx, "No default language is saved"))
				return nil
			}
			if dryRun {
				fmt.Fprintln(out, mlang.T(ctx, "Would remove the saved default language from {{.Path}}", map[string]any{"Path": path}))
				return nil
			}
			cfg.Lang = ""
			if err := clilang.WriteUserConfig(path, cfg); err != nil {
				return err
			}
			fmt.Fprintln(out, mlang.T(ctx, "Removed the saved default language; drugox follows the system language again"))
			return nil
		},
	}
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, mlang.T(ctx, "change nothing: print what would be removed"))
	return cmd
}
