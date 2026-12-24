package bot

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iagent"
)

// fakeCLIEnv 有值时，测试程序不执行测试，而是照这个值扮演 agent CLI，见 fakeCLI。
// 测试因此不需要装任何 agent CLI，写法和 internal/infra/iagent 的测试一样。
const fakeCLIEnv = "BOT_FAKE_CLI"

// TestMain 在 fakeCLIEnv 有值时当假的 CLI，不然执行测试。
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeCLIEnv); mode != "" {
		os.Exit(fakeCLI(mode))
	}
	os.Exit(m.Run())
}

// fakeCLI 照 mode 扮演 agent CLI，返回退出码。
func fakeCLI(mode string) int {
	fmt.Fprintln(os.Stderr, "progress of the cli")
	switch mode {
	case "echo": // 把提示原样当成回答
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			return 99
		}
	case "secrets": // 回答看不看得到机器人的密钥
		for _, name := range []string{"WECOM_BOT_ID", "WECOM_BOT_SECRET"} {
			_, ok := os.LookupEnv(name)
			fmt.Printf("%s=%t\n", name, ok)
		}
	case "fail": // 像 Claude Code 登录失败那样，原因也打在标准输出
		fmt.Print("Not logged in")
		fmt.Fprintln(os.Stderr, "login required")
		return 3
	}
	return 0
}

// botConfig 返回能用的配置段 bot，CLI 是照 mode 扮演的测试程序。
func botConfig(t *testing.T, mode string) map[string]any {
	t.Helper()
	t.Setenv(fakeCLIEnv, mode)
	exe, err := os.Executable()
	require.NoError(t, err)
	return map[string]any{
		"knowledge_dir":  t.TempDir(),
		"instructions":   "Answer briefly.",
		"agent":          map[string]any{"command": []string{exe}, "timeout": "1m"},
		"max_concurrent": 2,
		"history_turns":  5,
		"wecom":          map[string]any{"url": "wss://127.0.0.1:1", "bot_id": "", "secret": ""},
	}
}

// runApp 像 cmd/app 那样执行命令 args：配置段 bot 是 conf，lang.default_language 是 lang。
// 返回标准输出、标准错误和命令的错误，app.Main 会把这个错误打印出来。
func runApp(t *testing.T, conf map[string]any, lang string, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	// JSON 也是合法的 YAML
	config, err := json.Marshal(map[string]any{
		"app":  map[string]any{"name": "test", "env": "test"},
		"bot":  conf,
		"log":  map[string]any{"outputs": []any{map[string]any{"driver": "console", "format": "text", "stream": "stderr"}}},
		"lang": map[string]any{"source_language": "en", "default_language": lang, "languages": []string{"en", "zh-CN"}},
	})
	require.NoError(t, err)
	dir := t.TempDir()
	file := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(file, config, 0o600))

	cmd := app.Command(app.Options{
		Modules:    []app.Module{Module()},
		ConfigFile: file,
		EnvFile:    filepath.Join(dir, "no.env"),
	})
	var out, errOut bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&errOut)
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(t.Context())
	return out.String(), errOut.String(), err
}

// TestAskCommand 检查 bot ask 成功和失败时的输出：标准输出只有回答，提示语按 lang.default_language。
func TestAskCommand(t *testing.T) {
	for _, tc := range []struct{ lang, thinking, empty string }{
		{"zh-CN", "正在思考……\n", "问题是空的，请写上要问的内容"},
		{"en", "Thinking...\n", "The question is empty, please write what you want to ask"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			t.Run("answered", func(t *testing.T) {
				stdout, stderr, err := runApp(t, botConfig(t, "echo"), tc.lang, "bot", "ask", "最多借几本书？")
				require.NoError(t, err)
				assert.Equal(t, "# Instructions\n\nAnswer briefly.\n\n# Question\n\n最多借几本书？\n", stdout)
				assert.Equal(t, tc.thinking, stderr)
			})
			t.Run("cli failed", func(t *testing.T) {
				stdout, stderr, err := runApp(t, botConfig(t, "fail"), tc.lang, "bot", "ask", "最多借几本书？")
				exit, ok := errors.AsType[*iagent.ExitError](err)
				require.True(t, ok, "%v", err)
				assert.Equal(t, 3, exit.Code)
				require.ErrorContains(t, err, "exit code 3, 13 bytes on stdout")
				require.ErrorContains(t, err, "login required", "the developer sees the end of stderr")
				assert.Empty(t, stdout, "the output of a failed cli is not an answer")
				assert.Equal(t, tc.thinking, stderr)
			})
			t.Run("empty question", func(t *testing.T) {
				stdout, stderr, err := runApp(t, botConfig(t, "echo"), tc.lang, "bot", "ask", " \n")
				require.EqualError(t, err, tc.empty)
				assert.Empty(t, stdout)
				assert.Empty(t, stderr)
			})
		})
	}

	t.Run("question starting with a hyphen", func(t *testing.T) {
		stdout, _, err := runApp(t, botConfig(t, "echo"), "en", "bot", "ask", "--", "--help")
		require.NoError(t, err)
		assert.Contains(t, stdout, "# Question\n\n--help\n")
	})

	t.Run("cli not installed", func(t *testing.T) {
		conf := botConfig(t, "echo")
		conf["agent"] = map[string]any{"command": []string{"bot-no-such-cli", "exec"}, "timeout": "1m"}
		stdout, stderr, err := runApp(t, conf, "en", "bot", "ask", "question")
		require.ErrorContains(t, err, `"bot-no-such-cli"`)
		require.ErrorContains(t, err, "bot.agent.command")
		assert.Empty(t, stdout)
		assert.Empty(t, stderr, "it fails before thinking")
	})

	t.Run("cli does not see the secrets", func(t *testing.T) {
		t.Setenv("WECOM_BOT_ID", "id")
		t.Setenv("WECOM_BOT_SECRET", "secret")
		stdout, _, err := runApp(t, botConfig(t, "secrets"), "en", "bot", "ask", "question")
		require.NoError(t, err)
		assert.Equal(t, "WECOM_BOT_ID=false\nWECOM_BOT_SECRET=false\n", stdout)
	})
}

// TestBootConfig 检查配置不对时 Boot 报错，说清是哪一项；CLI 没装、没填 BotID 和 Secret 时不报错。
func TestBootConfig(t *testing.T) {
	agentConf := func(timeout string, command ...string) map[string]any {
		return map[string]any{"command": command, "timeout": timeout}
	}
	for _, tc := range []struct {
		name string
		key  string // 改哪一项
		val  any
		want []string // 错误里要有的，空的表示不出错
	}{
		{"cli not installed", "agent", agentConf("9m", "bot-no-such-cli"), nil},
		{"no history", "history_turns", 0, nil},
		{"no place", "max_concurrent", 0, []string{"bot.max_concurrent: must be at least 1, got 0"}},
		{"negative history", "history_turns", -1, []string{"bot.history_turns: must be at least 0, got -1"}},
		{"no timeout", "agent", agentConf("0s", "codex"), []string{"bot.agent.timeout: must be greater than 0 and at most 9m0s, got 0s"}},
		{"timeout too long", "agent", agentConf("9m1s", "codex"), []string{"bot.agent.timeout: must be greater than 0 and at most 9m0s, got 9m1s"}},
		{"no command", "agent", agentConf("1m"), []string{"bot.agent.command: must not be empty"}},
		{"every problem at once", "agent", agentConf("-1s", ""), []string{"bot.agent.command: ", "bot.agent.timeout: "}},
		{"no knowledge dir", "knowledge_dir", "", []string{"bot.knowledge_dir: "}},
		{"missing knowledge dir", "knowledge_dir", filepath.Join(t.TempDir(), "missing"), []string{"bot.knowledge_dir: "}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conf := botConfig(t, "echo")
			conf[tc.key] = tc.val
			// 问题是空的，Boot 成功时命令马上返回自己的错误，不会执行 CLI
			_, _, err := runApp(t, conf, "en", "bot", "ask", "")
			if tc.want == nil {
				require.EqualError(t, err, "The question is empty, please write what you want to ask")
				return
			}
			for _, want := range tc.want {
				require.ErrorContains(t, err, want)
			}
			require.ErrorContains(t, err, "boot module bot")
		})
	}
}
