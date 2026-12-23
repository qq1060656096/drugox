package cli

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang/extract"
)

// testLangEnv 返回一个 clilang.Env：环境变量是 vars，系统语言是 osLangs，用户配置文件放在临时目录里。
func testLangEnv(t *testing.T, vars map[string]string, osLangs ...string) clilang.Env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "drugox", "config.toml")
	return clilang.Env{
		Getenv:      func(k string) string { return vars[k] },
		ConfigPath:  func() (string, error) { return path, nil },
		OSLanguages: func() []string { return osLangs },
	}
}

// saveLang 把 lang 作为保存的默认语言写进 env 的用户配置文件。
func saveLang(t *testing.T, env clilang.Env, lang string) {
	t.Helper()
	path, err := env.ConfigPath()
	require.NoError(t, err)
	require.NoError(t, clilang.WriteUserConfig(path, clilang.UserConfig{Lang: lang}))
}

// isolateUserConfig 把用户配置目录指到临时目录（各平台 os.UserConfigDir 读的环境变量都改掉），
// 清掉 DRUGOX_LANG，返回此时的用户配置文件路径。确认路径在临时目录里，保证测试不会碰到真实的用户配置。
func isolateUserConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Setenv(clilang.EnvVar, "")
	path, err := clilang.UserConfigPath()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(path, home+string(filepath.Separator)), "the user config %s must be inside the temporary home %s", path, home)
	return path
}

// execCLI 在 env 下用 args 运行命令行，返回标准输出、标准错误和退出码。
func execCLI(t *testing.T, env clilang.Env, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = execute(args, &out, &errOut, "v0.1.0", env)
	return out.String(), errOut.String(), code
}

func TestExecuteLanguage(t *testing.T) {
	t.Run("system language", func(t *testing.T) {
		out, _, code := execCLI(t, testLangEnv(t, nil, "zh-Hans-CN"), "--help")
		require.Equal(t, 0, code)
		assert.Contains(t, out, "用法：")
		assert.Contains(t, out, "可用命令：")
	})
	t.Run("English by default", func(t *testing.T) {
		out, _, code := execCLI(t, testLangEnv(t, nil), "--help")
		require.Equal(t, 0, code)
		assert.Contains(t, out, "Usage:")
		assert.Contains(t, out, "Available Commands:")
		assert.Contains(t, out, `Use "drugox [command] --help" for more information about a command.`)
	})
	t.Run("flag", func(t *testing.T) {
		out, _, code := execCLI(t, testLangEnv(t, nil), "new", "--help", "--lang", "zh-CN")
		require.Equal(t, 0, code)
		assert.Contains(t, out, "new <目录>")
		assert.Contains(t, out, "--no-tidy")
		assert.Contains(t, out, "standard", "the profile list is still shown")
	})
	t.Run("profile descriptions", func(t *testing.T) {
		env := testLangEnv(t, nil)
		zh, errOut, code := execCLI(t, env, "profile", "--lang", "zh-CN")
		require.Equal(t, 0, code, errOut)
		assert.Contains(t, zh, "profile（drugox new <目录> --profile <名字>，默认是 empty）：")
		assert.Contains(t, zh, "  lite            基础入门：图书管理\n                  HTTP、CLI、CRUD、参数校验\n                  模块：book\n")
		en, errOut, code := execCLI(t, env, "profile", "list", "--lang", "en")
		require.Equal(t, 0, code, errOut)
		for _, e := range profiles {
			for _, text := range []string{e.title(t.Context()), e.covers(t.Context())} { // 没有翻译器时是英文原文
				assert.Contains(t, en, text, e.Name)
				assert.NotContains(t, zh, text, e.Name)
			}
		}
		help, errOut, code := execCLI(t, env, "new", "--help", "--lang", "zh-CN")
		require.Equal(t, 0, code, errOut)
		assert.Contains(t, help, zh)
	})
	t.Run("translated error", func(t *testing.T) {
		_, errOut, code := execCLI(t, testLangEnv(t, nil), "--lang", "zh-CN", "new", filepath.Join(t.TempDir(), "My App"), "--no-tidy")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "错误：")
		assert.Contains(t, errOut, "项目名")
	})
	t.Run("translated argument errors", func(t *testing.T) {
		_, errOut, code := execCLI(t, testLangEnv(t, nil, "zh-CN"), "new")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, "drugox new 需要 1 个参数，实际 0 个")

		_, errOut, code = execCLI(t, testLangEnv(t, nil, "zh-CN"), "verison")
		assert.Equal(t, 1, code)
		assert.Contains(t, errOut, `未知命令 "verison"`)
		assert.Contains(t, errOut, "version", "suggestions are kept")
	})
	t.Run("unsupported flag value", func(t *testing.T) {
		out, errOut, code := execCLI(t, testLangEnv(t, nil), "version", "--lang", "fr")
		assert.Equal(t, 1, code)
		assert.Empty(t, out, "the command does not run")
		assert.Contains(t, errOut, `invalid --lang "fr": unsupported language; supported: en, zh-CN`)
	})
	t.Run("unsupported env value", func(t *testing.T) {
		out, errOut, code := execCLI(t, testLangEnv(t, map[string]string{clilang.EnvVar: "fr"}), "version")
		assert.Equal(t, 0, code, "the command still runs")
		assert.Contains(t, out, "drugox v0.1.0")
		assert.Contains(t, errOut, "Warning: ignoring DRUGOX_LANG=fr: unsupported language")
	})
}

func TestNewLangContextErrors(t *testing.T) {
	t.Run("translations missing", func(t *testing.T) {
		useTranslationFiles(t, embed.FS{})
		ctx, err := newLangContext(clilang.SourceLanguage)
		require.ErrorIs(t, err, fs.ErrNotExist)
		assert.Nil(t, ctx)
	})
}

func TestLangCommands(t *testing.T) {
	env := testLangEnv(t, nil, "zh-Hans-CN")

	out, _, code := execCLI(t, env, "lang", "--lang", "en")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Language: en (the --lang flag)")
	assert.Contains(t, out, "Saved default: none")
	assert.Contains(t, out, "Supported: en, zh-CN")

	out, _, code = execCLI(t, env, "lang")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "语言：zh-CN（系统语言）")

	out, _, code = execCLI(t, env, "lang", "set", "en_US")
	require.Equal(t, 0, code)
	path, err := env.ConfigPath()
	require.NoError(t, err)
	assert.Contains(t, out, path)
	cfg, err := clilang.ReadUserConfig(path)
	require.NoError(t, err)
	assert.Equal(t, "en", cfg.Lang, "the language is saved in its supported form")

	out, _, code = execCLI(t, env, "lang")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Language: en (the saved default language)")
	assert.Contains(t, out, "Saved default: en (in "+path+")")

	_, errOut, code := execCLI(t, env, "lang", "set", "zh-TW")
	assert.Equal(t, 1, code)
	assert.Contains(t, errOut, `unsupported language "zh-TW"; supported: en, zh-CN`)

	out, _, code = execCLI(t, env, "lang", "unset")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Removed the saved default language", "this run still uses the saved language")
	assert.NoFileExists(t, path)

	out, _, code = execCLI(t, env, "lang", "unset")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "没有保存默认语言")
}

func TestLangSetNotesEnv(t *testing.T) {
	env := testLangEnv(t, map[string]string{clilang.EnvVar: "en"})
	out, _, code := execCLI(t, env, "lang", "set", "zh-CN")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Note: DRUGOX_LANG=en is set and takes precedence")
}

func TestLangUnsetFixesBrokenConfig(t *testing.T) {
	env := testLangEnv(t, nil)
	path, err := env.ConfigPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("lang = "), 0o644))

	out, errOut, code := execCLI(t, env, "lang", "unset")
	require.Equal(t, 0, code)
	assert.Contains(t, errOut, "Warning: ignoring the saved default language")
	assert.Contains(t, out, "Removed the saved default language")
	assert.NoFileExists(t, path)
}

// runWithEnv 在语言环境 env 下以英文执行命令行 args，返回标准输出和标准错误合在一起的内容，以及命令的错误。
func runWithEnv(t *testing.T, env clilang.Env, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newRootCommand(t.Context(), "v0.1.0", clilang.Selection{Lang: clilang.SourceLanguage}, env, &out, &out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestShowLangSource(t *testing.T) {
	tests := []struct {
		name    string
		vars    map[string]string
		osLangs []string
		want    string
	}{
		{name: "environment variable", vars: map[string]string{clilang.EnvVar: "en"}, osLangs: []string{"zh-CN"}, want: "Language: en (the DRUGOX_LANG environment variable)"},
		{name: "nothing set", want: "Language: en (no language is set or detected)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, _, code := execCLI(t, testLangEnv(t, tt.vars, tt.osLangs...), "lang")
			require.Equal(t, 0, code)
			assert.Contains(t, out, tt.want)
		})
	}
}

func TestLangSetErrors(t *testing.T) {
	t.Run("no user config directory", func(t *testing.T) {
		errNoDir := errors.New("no config dir")
		env := testLangEnv(t, nil)
		env.ConfigPath = func() (string, error) { return "", errNoDir }
		_, err := runWithEnv(t, env, "lang", "set", "en")
		require.ErrorIs(t, err, errNoDir)
		assert.EqualError(t, err, "cannot find the user config directory: no config dir")
	})
	t.Run("broken config file", func(t *testing.T) {
		env := testLangEnv(t, nil)
		path, err := env.ConfigPath()
		require.NoError(t, err)
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte("lang = "), 0o644))

		_, err = runWithEnv(t, env, "lang", "set", "en")
		require.ErrorContains(t, err, path)
		data, err := os.ReadFile(path)
		require.NoError(t, err)
		assert.Equal(t, "lang = ", string(data), "set does not overwrite a file it cannot parse")
	})
	t.Run("config directory is not writable", func(t *testing.T) {
		path := filepath.Join(readOnlyDir(t), "config.toml")
		env := testLangEnv(t, nil)
		env.ConfigPath = func() (string, error) { return path, nil }
		_, err := runWithEnv(t, env, "lang", "set", "en")
		require.ErrorIs(t, err, fs.ErrPermission)
		assert.NoFileExists(t, path)
	})
}

func TestLangUnsetErrors(t *testing.T) {
	t.Run("no user config directory", func(t *testing.T) {
		errNoDir := errors.New("no config dir")
		env := testLangEnv(t, nil)
		env.ConfigPath = func() (string, error) { return "", errNoDir }
		_, err := runWithEnv(t, env, "lang", "unset")
		require.ErrorIs(t, err, errNoDir)
		assert.EqualError(t, err, "cannot find the user config directory: no config dir")
	})
	t.Run("config path is a directory", func(t *testing.T) {
		// 读不了的配置文件 unset 本来会删掉，这里路径是非空目录，删不掉时报错，不删目录里的东西
		path := t.TempDir()
		keep := filepath.Join(path, "keep")
		require.NoError(t, os.WriteFile(keep, nil, 0o644))
		env := testLangEnv(t, nil)
		env.ConfigPath = func() (string, error) { return path, nil }

		_, err := runWithEnv(t, env, "lang", "unset")
		var pe *fs.PathError
		require.ErrorAs(t, err, &pe)
		assert.Equal(t, "remove", pe.Op)
		assert.Equal(t, path, pe.Path)
		assert.FileExists(t, keep)
	})
}

// TestTranslationsComplete 检查命令行的每段文字在每个翻译文件里都有译文，翻译文件里也没有代码不再使用的条目。
// 改了文字后更新翻译文件，再填上新的译文：
//
//	go generate ./cmd/drugox/internal/cli
func TestTranslationsComplete(t *testing.T) {
	msgs, warnings, err := extract.Scan(".")
	require.NoError(t, err)
	assert.Empty(t, warnings, "every text is a string literal")
	require.NotEmpty(t, msgs)

	for _, lang := range clilang.Supported[1:] {
		t.Run(lang, func(t *testing.T) {
			data, err := translationFiles.ReadFile("translations/" + lang + ".toml")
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

// TestLangDryRun 检查 lang set、lang unset 的 --dry-run 不改用户配置文件。
func TestLangDryRun(t *testing.T) {
	env := testLangEnv(t, nil)
	path, err := env.ConfigPath()
	require.NoError(t, err)

	out, _, code := execCLI(t, env, "lang", "set", "zh-CN", "--dry-run")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Would save the default language zh-CN in "+path)
	assert.NoFileExists(t, path)

	_, _, code = execCLI(t, env, "lang", "set", "zh-CN")
	require.Equal(t, 0, code)
	out, _, code = execCLI(t, env, "lang", "unset", "--dry-run", "--lang", "en")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Would remove the saved default language from "+path)
	cfg, err := clilang.ReadUserConfig(path)
	require.NoError(t, err)
	assert.Equal(t, "zh-CN", cfg.Lang, "the saved language is kept")
}
