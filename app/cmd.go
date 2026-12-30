package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
)

// drugoxPath 是 drugox 的 module 路径，version 命令用它在依赖里找 drugox 的版本。
const drugoxPath = "github.com/qq1060656096/drugox"

// readBuildInfo 是 version 命令读取编译信息用的函数。drugox 自己的测试程序里 drugox 是主模块，
// 不会出现在依赖里，测试替换它来模拟 drugox 作为依赖、被 replace、没有编译信息等情况。
var readBuildInfo = debug.ReadBuildInfo

// buildVersion 是应用的版本，不为空时 version 命令显示它，不看编译信息里主模块的版本。代码里不赋值，编译时用
// -ldflags "-X github.com/qq1060656096/drugox/app.buildVersion=<版本>" 写入：生成项目的 Dockerfile 就这样写，
// 镜像的构建上下文里没有 .git，Go 自己取不到版本。
var buildVersion string

// Main 执行根命令（见 Command），出错时把错误打印到标准错误并以状态码 1 退出。
// 项目的 main.go 里只调用它，传入注册的模块和项目的迁移：
//
//	func main() {
//		app.Main(app.Options{
//			Modules:    []app.Module{article.Module(), user.Module()},
//			Migrations: migrations.FS,
//		})
//	}
func Main(opts Options) {
	lctx := cliContext()
	if err := clilang.Execute(lctx, command(lctx, opts)); err != nil {
		fmt.Fprintln(os.Stderr, mlang.T(lctx, "Error: {{.Err}}", map[string]any{"Err": err}))
		os.Exit(1)
	}
}

// cliLangEnv 返回决定命令行语言时读取的环境，测试里换成固定的环境。
var cliLangEnv = clilang.DefaultEnv

// cliContext 返回翻译自带命令的文字（帮助、提示和命令自己的错误信息）用的 context，文字写成 mlang.T 里的英文原文，
// 译文在 translations/<语言>.toml 里。语言和 drugox 命令行一样决定，取第一个设置了的：DRUGOX_LANG 环境变量、
// drugox lang set 保存的默认语言、系统语言、英语；设置的值不是支持的语言时跳过。没有 --lang 参数：
// lang extract 和模块的命令可以有自己的 --lang。
//
// 它只管自带命令的文字。模块命令的帮助用 helpContext 翻译，语言相同；模块命令执行时 mlang.T(cmd.Context(), ...)
// 用的是应用的翻译器，按 lang.default_language 翻译，见 withApp。
func cliContext() context.Context {
	sel := clilang.Select(nil, cliLangEnv())
	lctx, err := clilang.NewContext(sel.Lang, appTranslations)
	if err != nil {
		// 翻译文件是内嵌的，TestTranslationsComplete 保证它们能加载；真的出错时显示英文原文
		return context.Background()
	}
	return lctx
}

// helpContext 返回模块的 Commands 用来翻译帮助文字的 context：语言同 lctx（命令行的语言），
// 译文按 newTranslator 的顺序加载 drugox 自带的、各模块的和项目 translations/ 的，模块的帮助因此和自带命令的帮助
// 用同一种语言。加载出错时返回 lctx，模块的帮助显示英文原文；执行命令时 New 加载同样的文件，会报出这个错误。
func helpContext(lctx context.Context, modules []Module) context.Context {
	lang, _ := mlang.LanguageFromContext(lctx)
	var fsys []fs.FS
	for _, b := range builtinTranslations {
		fsys = append(fsys, b.fsys)
	}
	for _, m := range modules {
		if m.Translations != nil {
			fsys = append(fsys, m.Translations)
		}
	}
	if fi, err := os.Stat(translationsDir); err == nil && fi.IsDir() {
		fsys = append(fsys, os.DirFS(translationsDir))
	}
	hctx, err := clilang.NewContext(cmp.Or(lang, clilang.SourceLanguage), fsys...)
	if err != nil {
		return lctx
	}
	return hctx
}

// Command 返回应用的根命令。全局 flag 有 --config 和 --env-file，
// 默认值是 opts 的 ConfigFile、EnvFile，为空时分别是 config/config.yaml、.env。子命令：
//
//	serve                启动 HTTP 服务，收到 SIGINT、SIGTERM 后优雅关闭
//	lang extract         从源码提取待翻译文本，写进各模块和项目的翻译文件
//	config check         加载并校验配置，打印生效的配置（敏感值打码）
//	module list          按注册顺序列出模块，并检查模块名和 Requires
//	route list           启动应用（不启动 HTTP），按路径列出所有路由和注册它们的模块
//	job list             列出所有模块的任务
//	job run              启动应用（不启动 HTTP），执行一次指定的任务
//	migrate status       只打开选中的数据库连接（不 Boot），列出每个目标库的迁移状态
//	migrate up           只打开选中的数据库连接（不 Boot），执行所有还没执行的迁移
//	queue status           创建应用（不 Boot），一个消费组一行，列出积压和待处理的死信
//	queue topic list       创建应用（不 Boot），列出声明的 topic 和它们在后端里的实际情况
//	queue topic create     创建应用（不 Boot），建出给了名字的 topic（没有声明的照命令行建，可以加进配置文件），
//	                       或者所有声明了、还不存在的 topic（--all）
//	queue consumer list    创建应用（不 Boot），列出消费组和它们用到的 topic
//	queue consumer create  创建应用（不 Boot），给还没有起始位置的消费组和死信消费组定下起始位置（配置里没有的照命令行建，
//	                       可以加进配置文件）
//	queue consumer lag     创建应用（不 Boot），列出消费组在各分区上的积压
//	queue consumer run     启动应用（不启动 HTTP），运行给了 group_id 的消费组或所有消费组（--all）的消费者，收到 SIGINT、SIGTERM 后平滑停止
//	queue dead-letter      查看（list、show）、重新处理（replay，启动应用）、跳过（skip）消费组的死信
//	version              打印应用和 drugox 的版本
//
// 这些命令和 cobra 的 completion 默认都挂上；opts 的 BuiltinCommands 不为 nil 时只挂其中列出的，写了不认识的名字时 panic。
// 编译时带了 drugox_app_all_commands 标签时不管 BuiltinCommands，全部挂上，给开发、运维用。
// 模块的 Commands 返回的命令也挂到根命令下，和内置命令（不管挂没挂）或别的模块的命令重名时 panic；只有 completion 可以由模块
// 自己提供，这时 cobra 不再加。模块的 Jobs 返回的任务名不合法
// 或者重复时也 panic。
//
// 自带命令的帮助、提示和命令自己的错误信息按命令行的语言翻译，见 cliContext。
//
// Main 执行它时还会检查帮助指向的命令是否存在：没有挂上的命令带 --help（如 serve --help）、分组命令后面跟了
// 未知的子命令（如 job bogus）时报未知命令、退出码 1，而不是显示上一级的帮助、退出码 0。自己执行返回的命令时没有这项检查。
func Command(opts Options) *cobra.Command {
	return command(cliContext(), opts)
}

// command 同 Command，自带命令的文字用 lctx 翻译。
func command(lctx context.Context, opts Options) *cobra.Command {
	modules := opts.Modules
	o := &opts
	root := &cobra.Command{
		Use:   filepath.Base(os.Args[0]),
		Short: mlang.T(lctx, "Application built with drugox"),
		// 设成可运行的命令，未知命令才会报翻译过的错误，而不是 cobra 自己的错误。
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 0 {
				return cmd.Help()
			}
			return clilang.UnknownCommand(lctx, cmd, args[0])
		},
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.PersistentFlags().StringVar(&o.ConfigFile, "config", cmp.Or(opts.ConfigFile, defaultConfigFile), mlang.T(lctx, "config file"))
	root.PersistentFlags().StringVar(&o.EnvFile, "env-file", cmp.Or(opts.EnvFile, defaultEnvFile), mlang.T(lctx, "env file, ignored if it does not exist"))
	// 模块的命令和任务共用一个 App，执行时才初始化
	a := new(App)
	commands := make([][]string, len(modules)) // commands[i] 是 modules[i] 加的命令名，给 module list 用
	builtins := []*cobra.Command{serveCommand(lctx, o), langCommand(lctx, o), configCommand(lctx, o), moduleCommand(lctx, modules, commands),
		routeCommand(lctx, o), jobCommand(lctx, o, a, moduleJobs(modules, a)), migrateCommand(lctx, o), queueCommand(lctx, o, a), versionCommand(lctx)}
	mount := mountedBuiltins(opts.BuiltinCommands, builtins, allCommands)
	for _, c := range builtins {
		if mount(c.Name()) {
			root.AddCommand(c)
		}
	}

	var hctx context.Context // 有模块加命令时才创建
	for i, m := range modules {
		if m.Commands == nil {
			continue
		}
		if hctx == nil {
			hctx = helpContext(lctx, modules)
		}
		for _, c := range m.Commands(hctx, a) {
			// 没挂的自带命令也算：带 drugox_app_all_commands 编译时它们都会挂上，两种编译的模块命令要一样
			if slices.ContainsFunc(builtins, func(b *cobra.Command) bool { return b.Name() == c.Name() }) {
				panic(fmt.Sprintf("app: command %q of module %s has the name of a built-in command", c.Name(), m.Name))
			}
			for _, existing := range root.Commands() {
				if existing.Name() == c.Name() {
					panic(fmt.Sprintf("app: command %q of module %s already exists", c.Name(), m.Name))
				}
			}
			bindApp(c, a, o)
			root.AddCommand(c)
			commands[i] = append(commands[i], c.Name())
		}
	}

	// cobra 在执行时才加 completion 命令，这里先加上，翻译它在命令列表里的说明；它的子命令的帮助是 cobra 的英文原文
	switch {
	case slices.ContainsFunc(commands, func(names []string) bool { return slices.Contains(names, completionCommand) }):
		// 模块自己加了 completion 命令时 cobra 不再加，说明也是模块自己的
	case !mount(completionCommand):
		// BuiltinCommands 没列 completion：执行时 cobra 也不能自己加上
		root.CompletionOptions.DisableDefaultCmd = true
	default:
		root.InitDefaultCompletionCmd()
		for _, c := range root.Commands() {
			if c.Name() == completionCommand {
				c.Short = mlang.T(lctx, "Generate the autocompletion script for the specified shell")
			}
		}
	}
	clilang.LocalizeHelp(lctx, root)
	return root
}

// completionCommand 是 cobra 自带的 completion 命令的名字，BuiltinCommands 里可以写它。
const completionCommand = "completion"

// mountedBuiltins 返回判断自带命令 name 要不要挂的函数：names 是 Options.BuiltinCommands，为 nil 或 all 为 true
// （带 drugox_app_all_commands 编译）时全部挂。builtins 是 drugox 的自带命令，加上 completion 就是 names 里能写的名字；
// 有不认识的名字时 panic，all 为 true 时也检查。
func mountedBuiltins(names []string, builtins []*cobra.Command, all bool) func(name string) bool {
	if names == nil {
		return func(string) bool { return true }
	}
	known := []string{completionCommand}
	for _, c := range builtins {
		known = append(known, c.Name())
	}
	for _, n := range names {
		if !slices.Contains(known, n) {
			slices.Sort(known)
			panic(fmt.Sprintf("app: unknown built-in command %q in BuiltinCommands; choose from %s", n, strings.Join(known, ", ")))
		}
	}
	if all {
		return func(string) bool { return true }
	}
	return func(name string) bool { return slices.Contains(names, name) }
}

// serveCommand 返回 serve 命令：New → Boot → Run，收到 SIGINT、SIGTERM 后用 http.shutdown_timeout 调用 Shutdown。
func serveCommand(lctx context.Context, opts *Options) *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: mlang.T(lctx, "Start the HTTP server"),
		Args:  clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()

			a, err := New(ctx, *opts)
			if err != nil {
				return err
			}
			err = a.Boot(ctx)
			if err == nil {
				err = a.Run(ctx)
			}
			stop() // 优雅关闭期间再收到信号时按默认行为直接退出

			sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.http.ShutdownTimeout)
			defer cancel()
			return errors.Join(err, a.Shutdown(sctx))
		},
	}
}

// versionCommand 返回 version 命令：打印应用（主模块）、drugox 和 Go 的版本。
func versionCommand(lctx context.Context) *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: mlang.T(lctx, "Print the application and drugox versions"),
		Args:  clilang.NoArgs(lctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			appPath, appVersion, drugoxVersion := "unknown", "unknown", "unknown"
			if bi, ok := readBuildInfo(); ok {
				// go run 单个文件时主模块没有路径和版本
				appPath, appVersion = cmp.Or(bi.Main.Path, appPath), cmp.Or(bi.Main.Version, "(devel)")
				if bi.Main.Path == drugoxPath {
					drugoxVersion = bi.Main.Version
				}
				for _, d := range bi.Deps {
					if d.Path != drugoxPath {
						continue
					}
					if d.Replace != nil {
						d = d.Replace
					}
					drugoxVersion = cmp.Or(d.Version, "(devel)")
				}
			}
			out := cmd.OutOrStdout()
			fmt.Fprintf(out, "app:    %s %s\n", appPath, cmp.Or(buildVersion, appVersion))
			fmt.Fprintf(out, "drugox: %s\n", drugoxVersion)
			fmt.Fprintf(out, "go:     %s\n", runtime.Version())
			return nil
		},
	}
}

// bindApp 让 c 和它的所有子命令在执行时先初始化并 Boot a，执行完后 Shutdown。
func bindApp(c *cobra.Command, a *App, opts *Options) {
	switch {
	case c.RunE != nil:
		run := c.RunE
		c.RunE = func(cmd *cobra.Command, args []string) error {
			return withApp(cmd, a, *opts, initOptions{}, func() error { return run(cmd, args) })
		}
	case c.Run != nil:
		run := c.Run
		c.Run = nil
		c.RunE = func(cmd *cobra.Command, args []string) error {
			return withApp(cmd, a, *opts, initOptions{}, func() error { run(cmd, args); return nil })
		}
	}
	for _, sub := range c.Commands() {
		bindApp(sub, a, opts)
	}
}

// withApp 初始化并 Boot a，把 a.Lang 放进 cmd 的 ctx 后调用 fn，最后用 http.shutdown_timeout 调用 Shutdown。
// 命令里 mlang.T(cmd.Context(), ...) 因此按 lang.default_language 翻译，和 HTTP 请求没协商出语言时一致。
func withApp(cmd *cobra.Command, a *App, opts Options, o initOptions, fn func() error) (err error) {
	ctx := cmd.Context()
	if err := a.init(ctx, opts, o); err != nil {
		return err
	}
	defer func() {
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.http.ShutdownTimeout)
		defer cancel()
		err = errors.Join(err, a.Shutdown(sctx))
	}()
	if err := a.Boot(ctx); err != nil {
		return err
	}
	cmd.SetContext(a.withDefault(mlang.WithTranslator(ctx, a.Lang)))
	return fn()
}
