package clilang

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testRoot 返回测试用的命令行：根命令 tool 下有 serve（不要参数）、get（要一个参数）、pair（要两个参数）
// 和分组命令 queue（下面有 list）。参数错误用 ctx 翻译，帮助已经本地化。
func testRoot(ctx context.Context) *cobra.Command {
	root := &cobra.Command{
		Use:  "tool",
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return UnknownCommand(ctx, cmd, args[0])
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	run := func(*cobra.Command, []string) error { return nil }
	queue := &cobra.Command{Use: "queue", Aliases: []string{"q"}, Example: "  tool queue list"}
	queue.AddCommand(&cobra.Command{Use: "list", Args: NoArgs(ctx), RunE: run})
	root.AddCommand(
		&cobra.Command{Use: "serve", Short: "Start", Args: NoArgs(ctx), RunE: run},
		&cobra.Command{Use: "get <id>", Args: ExactArgs(ctx, 1), RunE: run},
		&cobra.Command{Use: "pair <a> <b>", Args: ExactArgs(ctx, 2), RunE: run},
		queue,
	)
	root.PersistentFlags().String("config", "", "config file")
	LocalizeHelp(ctx, root)
	return root
}

// runRoot 用语言 lang 构建 testRoot 并执行 args，返回输出和错误。
func runRoot(t *testing.T, lang string, args ...string) (string, error) {
	t.Helper()
	ctx, err := NewContext(lang)
	require.NoError(t, err)
	root := testRoot(ctx)
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs(args)
	root.SetContext(ctx)
	err = Execute(ctx, root)
	return out.String(), err
}

func TestWrapError(t *testing.T) {
	err := WrapError("找不到文件", fs.ErrNotExist)
	assert.EqualError(t, err, "找不到文件")
	assert.ErrorIs(t, err, fs.ErrNotExist)

	err = WrapError("only a message", nil)
	assert.EqualError(t, err, "only a message")
	assert.NoError(t, errors.Unwrap(err))
}

func TestArgs(t *testing.T) {
	tests := []struct {
		name string
		lang string
		args []string
		want string // 错误信息，空表示没有错误
	}{
		{name: "no arguments wanted", lang: "en", args: []string{"serve"}},
		{name: "exact arguments", lang: "en", args: []string{"pair", "a", "b"}},
		{name: "one argument missing", lang: "en", args: []string{"get"}, want: "tool get takes 1 argument, got 0\n\nUsage:\n  tool get <id> [flags]"},
		{name: "several arguments wanted", lang: "en", args: []string{"pair", "a"}, want: "tool pair takes 2 arguments, got 1\n\nUsage:\n  tool pair <a> <b> [flags]"},
		{name: "too many arguments, translated", lang: "zh-CN", args: []string{"get", "1", "2"}, want: "tool get 需要 1 个参数，实际 2 个\n\n用法：\n  tool get <id> [flags]"},
		{name: "unexpected argument", lang: "en", args: []string{"serve", "now"}, want: `unknown command "now" for "tool serve"`},
		{name: "unexpected argument, translated", lang: "zh-CN", args: []string{"queue", "list", "all"}, want: `"tool queue list" 的未知命令 "all"`},
		{name: "unknown command with a suggestion", lang: "en", args: []string{"serv"}, want: "unknown command \"serv\" for \"tool\"\n\nDid you mean this?\n\tserve"},
		{name: "unknown command with a suggestion, translated", lang: "zh-CN", args: []string{"serv"}, want: "\"tool\" 的未知命令 \"serv\"\n\n你是不是要找：\n\tserve"},
		{name: "unknown command without suggestions", lang: "en", args: []string{"zzzzzz"}, want: `unknown command "zzzzzz" for "tool"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := runRoot(t, tt.lang, tt.args...)
			if tt.want == "" {
				require.NoError(t, err)
				return
			}
			assert.EqualError(t, err, tt.want)
		})
	}
}

func TestLocalizeHelp(t *testing.T) {
	tests := []struct {
		name string
		lang string
		args []string
		want []string
	}{
		{
			name: "source language",
			lang: "en",
			args: []string{"--help"},
			want: []string{
				"Usage:\n  tool [flags]\n  tool [command]\n",
				"Available Commands:\n",
				"  help        Help about any command\n",
				"  serve       Start\n",
				"Flags:\n",
				"help for tool\n",
				`Use "tool [command] --help" for more information about a command.` + "\n",
			},
		},
		{
			name: "translated",
			lang: "zh-CN",
			args: []string{"--help"},
			want: []string{
				"用法：\n  tool [flags]\n  tool [command]\n",
				"可用命令：\n",
				"  help        查看任意命令的帮助\n",
				"  serve       Start\n", // 命令自己的文字由调用方翻译
				"参数：\n",
				"tool 的帮助\n",
				`执行 "tool [command] --help" 查看命令的详细说明。` + "\n",
			},
		},
		{
			name: "without arguments the root prints the help",
			lang: "zh-CN",
			want: []string{"用法：\n  tool [flags]\n  tool [command]\n"},
		},
		{
			name: "subcommand",
			lang: "zh-CN",
			args: []string{"queue", "--help"},
			want: []string{
				"用法：\n  tool queue [command]\n",
				"别名：\n  queue, q\n",
				"示例：\n  tool queue list\n",
				"queue 的帮助\n",
				"全局参数：\n      --config string   config file\n",
				`执行 "tool queue [command] --help" 查看命令的详细说明。` + "\n",
			},
		},
		{
			name: "help command",
			lang: "zh-CN",
			args: []string{"help", "--help"},
			want: []string{"help 显示应用里任意命令的帮助。\n输入 tool help [命令路径] 查看完整说明。\n", "help 的帮助\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runRoot(t, tt.lang, tt.args...)
			require.NoError(t, err)
			for _, want := range tt.want {
				assert.Contains(t, out, want)
			}
		})
	}
}

func TestExecuteHelpOfUnknownCommands(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // 错误信息，空表示显示帮助、没有错误
	}{
		{name: "root", args: []string{"--help"}},
		{name: "command", args: []string{"serve", "--help"}},
		{name: "command that takes arguments, without them", args: []string{"get", "--help"}},
		{name: "command with its argument", args: []string{"get", "1", "-h"}},
		{name: "group", args: []string{"queue"}},
		{name: "group with --help", args: []string{"queue", "--help"}},
		{name: "help command", args: []string{"help", "queue", "list"}},
		{name: "help command for the root", args: []string{"help"}},
		{name: "unknown command with --help", args: []string{"bogus", "--help"}, want: `unknown command "bogus" for "tool"`},
		{name: "unknown command with -h and a flag", args: []string{"--config", "c.yaml", "serv", "-h"}, want: "unknown command \"serv\" for \"tool\"\n\nDid you mean this?\n\tserve"},
		{name: "unexpected argument with --help", args: []string{"serve", "now", "--help"}, want: `unknown command "now" for "tool serve"`},
		{name: "too many arguments with --help", args: []string{"get", "1", "2", "--help"}, want: "tool get takes 1 argument, got 2\n\nUsage:\n  tool get <id> [flags]"},
		{name: "unknown subcommand of a group", args: []string{"queue", "bogus"}, want: `unknown command "bogus" for "tool queue"`},
		{name: "unknown subcommand of a group with --help", args: []string{"q", "bogus", "--help"}, want: `unknown command "bogus" for "tool queue"`},
		{name: "help command for an unknown command", args: []string{"help", "bogus"}, want: `unknown command "bogus" for "tool"`},
		{name: "help command for an unknown subcommand", args: []string{"help", "queue", "bogus"}, want: `unknown command "bogus" for "tool queue"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := runRoot(t, "en", tt.args...)
			if tt.want == "" {
				require.NoError(t, err)
				assert.Contains(t, out, "Usage:")
				return
			}
			assert.EqualError(t, err, tt.want)
			assert.Empty(t, out, "no help is shown for an unknown command")
		})
	}
}

func TestExecuteFlagErrors(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		en, zhCN string
	}{
		{name: "unknown flag", args: []string{"serve", "--lang", "en"}, en: "unknown flag: --lang", zhCN: "未知参数：--lang"},
		{name: "unknown shorthand", args: []string{"serve", "-vx"}, en: "unknown shorthand flag: 'x' in -x", zhCN: "未知的短参数：-x 里的 'x'"},
		{name: "missing value", args: []string{"serve", "--port"}, en: "flag needs an argument: --port", zhCN: "参数 --port 需要一个值"},
		{name: "missing shorthand value", args: []string{"serve", "-p"}, en: "flag needs an argument: 'p' in -p", zhCN: "-p 里的参数 'p' 需要一个值"},
		{
			name: "invalid value", args: []string{"serve", "--port", "abc"},
			en:   `invalid argument "abc" for "-p, --port" flag: strconv.ParseInt: parsing "abc": invalid syntax`,
			zhCN: `参数 "-p, --port" 的值 "abc" 不合法：strconv.ParseInt: parsing "abc": invalid syntax`,
		},
		{name: "bad syntax", args: []string{"serve", "---port"}, en: "bad flag syntax: ---port", zhCN: "参数格式不对：---port"},
		{
			name: "persistent flag of the root, suggested", args: []string{"get", "1", "--confg", "c.yaml"},
			en: "unknown flag: --confg\n\nDid you mean this?\n\t--config", zhCN: "未知参数：--confg\n\n你是不是要找：\n\t--config",
		},
		{
			name: "suggestions by spelling and prefix", args: []string{"serve", "--prot", "80"},
			en: "unknown flag: --prot\n\nDid you mean this?\n\t--port", zhCN: "未知参数：--prot\n\n你是不是要找：\n\t--port",
		},
		{
			name: "suggestion with a missing hyphen", args: []string{"serve", "--dryrun"},
			en: "unknown flag: --dryrun\n\nDid you mean this?\n\t--dry-run", zhCN: "未知参数：--dryrun\n\n你是不是要找：\n\t--dry-run",
		},
		{name: "hidden flags are not suggested", args: []string{"serve", "--secrte"}, en: "unknown flag: --secrte", zhCN: "未知参数：--secrte"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for lang, want := range map[string]string{"en": tt.en, "zh-CN": tt.zhCN} {
				ctx, err := NewContext(lang)
				require.NoError(t, err)
				root := testRoot(ctx)
				serve, _, err := root.Find([]string{"serve"})
				require.NoError(t, err)
				serve.Flags().BoolP("verbose", "v", false, "verbose")
				serve.Flags().IntP("port", "p", 0, "port")
				serve.Flags().Bool("dry-run", false, "dry run")
				serve.Flags().Bool("secret", false, "secret")
				require.NoError(t, serve.Flags().MarkHidden("secret"))
				root.SetOut(io.Discard)
				root.SetErr(io.Discard)
				root.SetArgs(tt.args)
				root.SetContext(ctx)
				err = Execute(ctx, root)
				require.EqualError(t, err, want, lang)
				if lang == "en" {
					first, _, _ := strings.Cut(want, "\n")
					assert.EqualError(t, errors.Unwrap(err), first, "the English text is pflag's")
				}
			}
		})
	}
}

func TestEditDistance(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"port", "port", 0},
		{"", "port", 4},
		{"modpath", "mod-path", 1},
		{"titel", "title", 2},
		{"confg", "config", 1},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, editDistance(tt.a, tt.b), tt.a+" "+tt.b)
		assert.Equal(t, tt.want, editDistance(tt.b, tt.a), tt.b+" "+tt.a)
	}
}
