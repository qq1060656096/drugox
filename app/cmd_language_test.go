package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlang/extract"
)

// TestCommandLanguage 检查自带命令的帮助、提示和自己的错误信息按命令行的语言翻译，
// 表格和模块命令执行时的文字不跟着变。其他测试都固定用英语（见 helper_test.go 的 init）。
func TestCommandLanguage(t *testing.T) {
	useCLILang(t, "zh-CN")
	missing := filepath.Join(t.TempDir(), "missing.yaml") // 这些命令不读配置，配置文件不存在也能执行
	name := filepath.Base(os.Args[0])                     // 根命令的名字

	t.Run("root help", func(t *testing.T) {
		out, _, err := execute(t, testContext(t), nil, "--help")
		require.NoError(t, err)
		bare, _, err := execute(t, testContext(t), nil)
		require.NoError(t, err)
		assert.Equal(t, out, bare, "without a command the root prints the help")
		for _, want := range []string{
			"用 drugox 构建的应用\n",
			"用法：\n  " + name + " [flags]\n  " + name + " [command]\n",
			"可用命令：\n",
			"  completion  生成指定 shell 的自动补全脚本\n",
			"  help        查看任意命令的帮助\n",
			"  serve       启动 HTTP 服务\n",
			"参数：\n",
			`配置文件 (default "config/config.yaml")`,
			name + " 的帮助\n",
			`执行 "` + name + ` [command] --help" 查看命令的详细说明。`,
		} {
			assert.Contains(t, out, want)
		}
	})

	t.Run("command help", func(t *testing.T) {
		out, _, err := execute(t, testContext(t), nil, "queue", "consumer", "run", "--help")
		require.NoError(t, err)
		for _, want := range []string{
			"group_id 和 --all 必须给一个。\n",
			"用法：\n  " + name + " queue consumer run (--all | group_id...) [flags]\n",
			"示例：\n  queue consumer run --all\n", // 示例是命令，不翻译
			"      --all                 运行所有消费组的消费者\n",
			"全局参数：\n",
		} {
			assert.Contains(t, out, want)
		}
	})

	t.Run("notes", func(t *testing.T) {
		out, errOut, err := execute(t, testContext(t), nil, "module", "list", "--config", missing)
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, "没有注册模块\n", errOut)
	})

	t.Run("tables stay in English", func(t *testing.T) {
		out, _, err := execute(t, testContext(t), []Module{{Name: "user"}}, "module", "list", "--config", missing)
		require.NoError(t, err)
		assert.Equal(t, "NAME  REQUIRES  PROVIDES  COMMANDS\nuser  -         -         -\n", out)
	})

	t.Run("errors", func(t *testing.T) {
		tests := []struct {
			args []string
			want string
		}{
			{[]string{"queue", "consumer", "run"}, "用 group_id 或 --all 说明要运行哪些消费组"},
			{[]string{"queue", "consumer", "run", "--all", "order.inventory"}, "--all 和 group_id 不能同时给"},
			{[]string{"queue", "dead-letter", "replay", "order.inventory"}, "用 --all 或大于 0 的 --limit 写明要重新处理多少条死信"},
			{[]string{"queue", "dead-letter", "skip", "order.inventory"}, "用 --all 或大于 0 的 --limit 写明要跳过多少条死信"},
			{[]string{"queue", "dead-letter", "skip", "order.inventory", "--all", "--limit", "2"}, "--all 和 --limit 不能同时使用"},
			{[]string{"queue", "dead-letter", "show", "order.inventory", "--offset", "3"}, "--offset 需要正好一个 --partition"},
			{[]string{"job", "run", "user:missing"}, `没有任务 "user:missing"，任务名是 <module>:<job>，用 job list 查看有哪些任务`},
			{[]string{"job", "run"}, name + " job run 需要 1 个参数，实际 0 个\n\n用法：\n  " + name + " job run <module>:<job> [flags]"},
			{[]string{"serve", "extra"}, `"` + name + ` serve" 的未知命令 "extra"`},
			{[]string{"serv"}, `"` + name + `" 的未知命令 "serv"` + "\n\n你是不是要找：\n\tserve"},
		}
		for _, tt := range tests {
			_, _, err := execute(t, testContext(t), nil, append(tt.args, "--config", missing)...)
			assert.EqualError(t, err, tt.want, tt.args)
		}
	})

	t.Run("translated errors keep their cause", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t))
		_, _, err := executeOptions(t, testContext(t), Options{ConfigFile: cfg}, "queue", "topic", "list")
		require.ErrorIs(t, err, errQueueNotConfigured)
		assert.EqualError(t, err, "没有配置 queue 段\n要给项目加上消息队列，在项目根目录执行 drugox queue add database（或 kafka），再照它打印的下一步做；加上的连接名是 main")

		_, _, err = execute(t, testContext(t), nil, "lang", "extract", "--lang", "not a language")
		require.EqualError(t, err, `语言 "not a language" 无效：language: tag is not well-formed`)
		assert.ErrorContains(t, errorsUnwrap(t, err), "tag is not well-formed")
	})

	t.Run("plural summaries", func(t *testing.T) {
		lctx := cliContext()
		assert.Equal(t, "已跳过 order.inventory 的 1 条死信", mlang.FormatPlural(lctx, 1,
			"skipped {{.Count}} dead letter of {{.GroupID}}",
			"skipped {{.Count}} dead letters of {{.GroupID}}", map[string]any{"GroupID": "order.inventory"}))
	})

	t.Run("module commands follow the application language", func(t *testing.T) {
		// 模块命令里的 mlang.T(cmd.Context(), ...) 用应用的翻译器，按 lang.default_language（这里是 en）翻译，
		// 不随命令行的语言变
		cfg, _ := writeConfig(t, baseConfig(t))
		hello := Module{Name: "hello", Commands: func(context.Context, *App) []*cobra.Command {
			return []*cobra.Command{{
				Use: "greet",
				RunE: func(cmd *cobra.Command, _ []string) error {
					cmd.Println(mlang.T(cmd.Context(), "Missing tenant"))
					return nil
				},
			}}
		}}
		out, _, err := executeOptions(t, testContext(t), Options{ConfigFile: cfg, Modules: []Module{hello}}, "greet")
		require.NoError(t, err)
		assert.Equal(t, "Missing tenant\n", out)
	})

	t.Run("module command help follows the command-line language", func(t *testing.T) {
		// 帮助用 Commands 拿到的 ctx 翻译：语言是命令行的（zh-CN），模块和项目 translations/ 的译文都能用
		dir := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(dir, translationsDir), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, translationsDir, "zh-CN.toml"), []byte(`"name to greet" = "要问候的名字"`+"\n"), 0o644))
		t.Chdir(dir)
		hello := Module{
			Name:         "hello",
			Translations: fstest.MapFS{"zh-CN.toml": {Data: []byte(`"Print a greeting" = "打印问候"` + "\n")}},
			Commands: func(ctx context.Context, _ *App) []*cobra.Command {
				greet := &cobra.Command{Use: "greet", Short: mlang.T(ctx, "Print a greeting"), Run: func(*cobra.Command, []string) {}}
				greet.Flags().String("name", "", mlang.T(ctx, "name to greet"))
				return []*cobra.Command{greet}
			},
		}
		out, _, err := execute(t, testContext(t), []Module{hello}, "--help")
		require.NoError(t, err)
		assert.Contains(t, out, "  greet       打印问候\n")
		out, _, err = execute(t, testContext(t), []Module{hello}, "greet", "--help")
		require.NoError(t, err)
		assert.Contains(t, out, "--name string   要问候的名字\n")
	})

	t.Run("a module's completion command is left alone", func(t *testing.T) {
		own := Module{Name: "shell", Commands: func(context.Context, *App) []*cobra.Command {
			return []*cobra.Command{{Use: "completion", Short: "Own completion", Run: func(*cobra.Command, []string) {}}}
		}}
		out, _, err := execute(t, testContext(t), []Module{own}, "--help")
		require.NoError(t, err)
		assert.Contains(t, out, "  completion  Own completion\n")
	})
}

// errorsUnwrap 返回 err 包装的错误，没有时让测试失败。
func errorsUnwrap(t *testing.T, err error) error {
	t.Helper()
	u, ok := err.(interface{ Unwrap() error })
	require.True(t, ok, "%T does not wrap an error", err)
	require.Error(t, u.Unwrap())
	return u.Unwrap()
}

// TestCLIContext 检查命令行语言的来源：DRUGOX_LANG、drugox lang set 保存的默认语言、系统语言，都没有时是英语；
// 设置的值不是支持的语言时跳过，不报错。选择的细节在 clilang 包里测。
func TestCLIContext(t *testing.T) {
	saved := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, clilang.WriteUserConfig(saved, clilang.UserConfig{Lang: "zh-CN"}))
	noConfig := func() (string, error) { return "", os.ErrNotExist }
	noOS := func() []string { return nil }
	env := func(vars map[string]string) func(string) string {
		return func(key string) string { return vars[key] }
	}

	tests := []struct {
		name string
		env  clilang.Env
		want string
	}{
		{"nothing set", clilang.Env{Getenv: env(nil), ConfigPath: noConfig, OSLanguages: noOS}, "Start the HTTP server"},
		{"DRUGOX_LANG", clilang.Env{Getenv: env(map[string]string{clilang.EnvVar: "zh-CN"}), ConfigPath: noConfig, OSLanguages: noOS}, "启动 HTTP 服务"},
		{
			"DRUGOX_LANG wins over the saved default",
			clilang.Env{Getenv: env(map[string]string{clilang.EnvVar: "en"}), ConfigPath: func() (string, error) { return saved, nil }, OSLanguages: noOS},
			"Start the HTTP server",
		},
		{"saved default", clilang.Env{Getenv: env(nil), ConfigPath: func() (string, error) { return saved, nil }, OSLanguages: noOS}, "启动 HTTP 服务"},
		{"locale", clilang.Env{Getenv: env(map[string]string{"LANG": "zh_CN.UTF-8"}), ConfigPath: noConfig, OSLanguages: noOS}, "启动 HTTP 服务"},
		{"system settings", clilang.Env{Getenv: env(nil), ConfigPath: noConfig, OSLanguages: func() []string { return []string{"zh-Hans-CN", "en-CN"} }}, "启动 HTTP 服务"},
		{
			"unsupported values are skipped",
			clilang.Env{Getenv: env(map[string]string{clilang.EnvVar: "ja", "LANG": "fr_FR.UTF-8"}), ConfigPath: noConfig, OSLanguages: noOS},
			"Start the HTTP server",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cliLangEnv = func() clilang.Env { return tt.env }
			t.Cleanup(func() { useLangEnv("") })
			assert.Equal(t, tt.want, mlang.T(cliContext(), "Start the HTTP server"))

			serve, _, err := Command(Options{}).Find([]string{"serve"})
			require.NoError(t, err)
			assert.Equal(t, tt.want, serve.Short)
		})
	}

	t.Run("broken translations fall back to the source text", func(t *testing.T) {
		// 内嵌的翻译文件加载不了时 cliContext 退回 context.Background()，命令照常构建，文字是英文原文
		saved := appTranslations
		appTranslations = fstest.MapFS{"zh-CN.toml": {Data: []byte("[broken")}}
		t.Cleanup(func() { appTranslations = saved })
		useCLILang(t, "zh-CN")

		lctx := cliContext()
		assert.Equal(t, context.Background(), lctx)
		serve, _, err := command(lctx, Options{}).Find([]string{"serve"})
		require.NoError(t, err)
		assert.Equal(t, "Start the HTTP server", serve.Short)
	})
}

// TestTranslationsComplete 检查 app 的每段文字在每种语言里都有译文，翻译文件里也没有代码不再使用的条目。
// 改了文字后更新翻译文件，再填上新的译文：
//
//	go generate ./app
func TestTranslationsComplete(t *testing.T) {
	msgs, warnings, err := extract.Scan(".")
	require.NoError(t, err)
	assert.Empty(t, warnings, "every text is a string literal")
	require.NotEmpty(t, msgs)

	for _, lang := range clilang.Supported[1:] {
		t.Run(lang, func(t *testing.T) {
			data, err := translations.ReadFile("translations/" + lang + ".toml")
			require.NoError(t, err)
			var file map[string]map[string]string
			require.NoError(t, toml.Unmarshal(data, &file))

			ids := make(map[string]bool, len(msgs))
			for _, m := range msgs {
				ids[m.ID] = true
				assert.NotEmpty(t, file[m.ID]["other"], "missing translation of %q", m.ID)
			}
			for id := range file {
				assert.True(t, ids[id], "unused translation of %q", id)
			}
		})
	}
}
