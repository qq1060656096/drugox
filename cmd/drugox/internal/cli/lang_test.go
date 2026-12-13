package cli

import (
	"bytes"
	"embed"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang/extract"
	"github.com/qq1060656096/drugox/profiles"
)

// testLangEnv 返回一个 langEnv：环境变量是 vars，系统语言是 osLangs，用户配置文件放在临时目录里。
func testLangEnv(t *testing.T, vars map[string]string, osLangs ...string) langEnv {
	t.Helper()
	path := filepath.Join(t.TempDir(), "drugox", "config.toml")
	return langEnv{
		getenv:      func(k string) string { return vars[k] },
		configPath:  func() (string, error) { return path, nil },
		osLanguages: func() []string { return osLangs },
	}
}

// saveLang 把 lang 作为保存的默认语言写进 env 的用户配置文件。
func saveLang(t *testing.T, env langEnv, lang string) {
	t.Helper()
	path, err := env.configPath()
	require.NoError(t, err)
	require.NoError(t, writeUserConfig(path, userConfig{Lang: lang}))
}

// isolateUserConfig 把用户配置目录指到临时目录（各平台 os.UserConfigDir 读的环境变量都改掉），
// 清掉 DRUGOX_LANG，返回此时的用户配置文件路径。确认路径在临时目录里，保证测试不会碰到真实的用户配置。
func isolateUserConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Setenv(langEnvVar, "")
	path, err := userConfigPath()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(path, home+string(filepath.Separator)), "the user config %s must be inside the temporary home %s", path, home)
	return path
}

// execCLI 在 env 下用 args 运行命令行，返回标准输出、标准错误和退出码。
func execCLI(t *testing.T, env langEnv, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = execute(args, &out, &errOut, "v0.1.0", env)
	return out.String(), errOut.String(), code
}

func TestLangFlag(t *testing.T) {
	tests := []struct {
		name   string
		args   []string
		want   string
		wantOK bool
	}{
		{name: "none", args: []string{"new", "demo"}},
		{name: "separate value", args: []string{"--lang", "zh-CN", "version"}, want: "zh-CN", wantOK: true},
		{name: "equals sign", args: []string{"new", "demo", "--lang=en"}, want: "en", wantOK: true},
		{name: "last one wins", args: []string{"--lang", "en", "version", "--lang=zh-CN"}, want: "zh-CN", wantOK: true},
		{name: "missing value", args: []string{"version", "--lang"}},
		{name: "after --", args: []string{"version", "--", "--lang", "zh-CN"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := langFlag(tt.args)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMatchLanguage(t *testing.T) {
	tests := []struct {
		prefs  []string
		want   string
		wantOK bool
	}{
		{prefs: []string{"zh-CN"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"zh-cn"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"zh_CN.UTF-8"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"zh-Hans-CN"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"zh"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"en_US.UTF-8"}, want: "en", wantOK: true},
		{prefs: []string{"en-GB"}, want: "en", wantOK: true},
		{prefs: []string{"de_DE@euro"}},
		{prefs: []string{"zh-TW"}},
		{prefs: []string{"fr-FR"}},
		{prefs: []string{"C"}},
		{prefs: []string{"C.UTF-8"}},
		{prefs: []string{"POSIX"}},
		{prefs: []string{""}},
		{prefs: []string{"not a language"}},
		{prefs: nil},
		{prefs: []string{"fr-FR", "zh-Hans-CN"}, want: "zh-CN", wantOK: true},
		{prefs: []string{"ja", "en-US", "zh-CN"}, want: "en", wantOK: true},
	}
	for _, tt := range tests {
		t.Run(strings.Join(tt.prefs, ","), func(t *testing.T) {
			got, ok := matchLanguage(tt.prefs...)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestLocaleLanguages(t *testing.T) {
	tests := []struct {
		name string
		vars map[string]string
		want []string
	}{
		{name: "nothing set", vars: nil, want: nil},
		{name: "LANG", vars: map[string]string{"LANG": "zh_CN.UTF-8"}, want: []string{"zh_CN.UTF-8"}},
		{name: "LC_ALL wins", vars: map[string]string{"LC_ALL": "en_US.UTF-8", "LC_MESSAGES": "de_DE", "LANG": "zh_CN.UTF-8"}, want: []string{"en_US.UTF-8"}},
		{name: "LC_MESSAGES before LANG", vars: map[string]string{"LC_MESSAGES": "de_DE", "LANG": "zh_CN.UTF-8"}, want: []string{"de_DE"}},
		{name: "LANGUAGE list first", vars: map[string]string{"LANGUAGE": "fr:zh_CN", "LANG": "en_US.UTF-8"}, want: []string{"fr", "zh_CN", "en_US.UTF-8"}},
		{name: "C locale ignores LANGUAGE", vars: map[string]string{"LANGUAGE": "zh_CN", "LANG": "C.UTF-8"}, want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, localeLanguages(func(k string) string { return tt.vars[k] }))
		})
	}
}

func TestSelectLanguage(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		vars       map[string]string
		saved      string
		osLangs    []string
		want       string
		wantSource langSource
		check      func(t *testing.T, s langSelection)
	}{
		{name: "nothing set", want: "en", wantSource: sourceDefault},
		{name: "OS settings", osLangs: []string{"zh-Hans-CN", "en"}, want: "zh-CN", wantSource: sourceSystem},
		{name: "locale before OS settings", vars: map[string]string{"LANG": "en_US.UTF-8"}, osLangs: []string{"zh-Hans-CN"}, want: "en", wantSource: sourceSystem},
		{name: "unsupported locale falls through to OS settings", vars: map[string]string{"LANG": "fr_FR.UTF-8"}, osLangs: []string{"zh-Hans-CN"}, want: "zh-CN", wantSource: sourceSystem},
		{name: "unsupported system language", vars: map[string]string{"LANG": "ja_JP.UTF-8"}, osLangs: []string{"zh-Hant-TW"}, want: "en", wantSource: sourceDefault},
		{name: "saved before system", saved: "en", vars: map[string]string{"LANG": "zh_CN.UTF-8"}, want: "en", wantSource: sourceSaved},
		{name: "env before saved", saved: "en", vars: map[string]string{langEnvVar: "zh-CN"}, want: "zh-CN", wantSource: sourceEnv},
		{name: "flag before env", args: []string{"--lang", "en"}, vars: map[string]string{langEnvVar: "zh-CN"}, want: "en", wantSource: sourceFlag},
		{
			name: "bad flag is recorded and skipped", args: []string{"--lang=fr"}, vars: map[string]string{langEnvVar: "zh_CN"},
			want: "zh-CN", wantSource: sourceEnv,
			check: func(t *testing.T, s langSelection) { assert.Equal(t, "fr", s.BadFlag) },
		},
		{
			name: "bad env is recorded and skipped", vars: map[string]string{langEnvVar: "klingon"}, saved: "zh-CN",
			want: "zh-CN", wantSource: sourceSaved,
			check: func(t *testing.T, s langSelection) { assert.Equal(t, "klingon", s.BadEnv) },
		},
		{
			name: "bad saved language is recorded and skipped", saved: "fr", osLangs: []string{"zh-CN"},
			want: "zh-CN", wantSource: sourceSystem,
			check: func(t *testing.T, s langSelection) {
				assert.Equal(t, "fr", s.Saved)
				assert.Equal(t, "fr", s.BadSaved)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testLangEnv(t, tt.vars, tt.osLangs...)
			if tt.saved != "" {
				saveLang(t, env, tt.saved)
			}
			s := selectLanguage(tt.args, env)
			assert.Equal(t, tt.want, s.Lang)
			assert.Equal(t, tt.wantSource, s.Source)
			assert.NoError(t, s.ConfigErr)
			if tt.check != nil {
				tt.check(t, s)
			}
		})
	}
}

func TestSelectLanguageBrokenConfig(t *testing.T) {
	env := testLangEnv(t, nil, "zh-CN")
	path, err := env.configPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("lang = "), 0o644))

	s := selectLanguage(nil, env)
	assert.Error(t, s.ConfigErr)
	assert.Equal(t, "zh-CN", s.Lang, "a broken config file does not stop the system language")
}

func TestParseAppleLanguages(t *testing.T) {
	out := "(\n    \"zh-Hans-CN\",\n    en,\n    \"ja-JP\"\n)\n"
	assert.Equal(t, []string{"zh-Hans-CN", "en", "ja-JP"}, parseAppleLanguages([]byte(out)))
	assert.Empty(t, parseAppleLanguages(nil))
}

func TestUserConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drugox", "config.toml")

	cfg, err := readUserConfig(path)
	require.NoError(t, err, "a missing file is the zero config")
	assert.Equal(t, userConfig{}, cfg)

	require.NoError(t, writeUserConfig(path, userConfig{Lang: "zh-CN"}))
	cfg, err = readUserConfig(path)
	require.NoError(t, err)
	assert.Equal(t, "zh-CN", cfg.Lang)

	require.NoError(t, writeUserConfig(path, userConfig{}))
	assert.NoFileExists(t, path, "the zero config removes the file")
	require.NoError(t, writeUserConfig(path, userConfig{}), "removing a missing file is not an error")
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
		assert.Contains(t, out, "hello", "the profile list is still shown")
	})
	t.Run("profile descriptions", func(t *testing.T) {
		list, err := profiles.List()
		require.NoError(t, err)
		env := testLangEnv(t, nil)
		zh, errOut, code := execCLI(t, env, "profile", "--lang", "zh-CN")
		require.Equal(t, 0, code, errOut)
		assert.Contains(t, zh, "可用的 profile：")
		assert.Contains(t, zh, "文章增删改查")
		en, errOut, code := execCLI(t, env, "profile", "list", "--lang", "en")
		require.Equal(t, 0, code, errOut)
		for _, p := range list {
			assert.Contains(t, en, p.Description, p.Name)
			assert.NotContains(t, zh, p.Description, p.Name)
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
		out, errOut, code := execCLI(t, testLangEnv(t, map[string]string{langEnvVar: "fr"}), "version")
		assert.Equal(t, 0, code, "the command still runs")
		assert.Contains(t, out, "drugox v0.1.0")
		assert.Contains(t, errOut, "Warning: ignoring DRUGOX_LANG=fr: unsupported language")
	})
}

func TestNewLangContextErrors(t *testing.T) {
	t.Run("invalid supported language", func(t *testing.T) {
		// 支持的语言写错时 mlang.New 校验失败。改的是包级变量，测试结束时恢复
		saved := supportedLanguages
		supportedLanguages = []string{sourceLanguage, "not a language"}
		t.Cleanup(func() { supportedLanguages = saved })

		ctx, err := newLangContext(sourceLanguage)
		require.ErrorContains(t, err, `languages[1] "not a language"`)
		assert.Nil(t, ctx)
	})
	t.Run("translations missing", func(t *testing.T) {
		useTranslationFiles(t, embed.FS{})
		ctx, err := newLangContext(sourceLanguage)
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
	path, err := env.configPath()
	require.NoError(t, err)
	assert.Contains(t, out, path)
	cfg, err := readUserConfig(path)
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
	env := testLangEnv(t, map[string]string{langEnvVar: "en"})
	out, _, code := execCLI(t, env, "lang", "set", "zh-CN")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "Note: DRUGOX_LANG=en is set and takes precedence")
}

func TestLangUnsetFixesBrokenConfig(t *testing.T) {
	env := testLangEnv(t, nil)
	path, err := env.configPath()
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
func runWithEnv(t *testing.T, env langEnv, args ...string) (string, error) {
	t.Helper()
	cmd := newRootCommand(t.Context(), "v0.1.0", langSelection{Lang: sourceLanguage}, env)
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

func TestUserConfigPath(t *testing.T) {
	t.Run("user config directory", func(t *testing.T) {
		path := isolateUserConfig(t)
		dir, err := os.UserConfigDir()
		require.NoError(t, err)
		assert.Equal(t, filepath.Join(dir, "drugox", "config.toml"), path)
	})
	t.Run("no home directory", func(t *testing.T) {
		for _, k := range []string{"HOME", "XDG_CONFIG_HOME", "AppData", "home"} {
			t.Setenv(k, "")
		}
		if _, err := os.UserConfigDir(); err == nil {
			t.Skip("os.UserConfigDir does not fail without these variables on " + runtime.GOOS)
		}
		path, err := userConfigPath()
		require.Error(t, err)
		assert.Empty(t, path)
	})
}

func TestUserConfigErrors(t *testing.T) {
	t.Run("read a directory", func(t *testing.T) {
		cfg, err := readUserConfig(t.TempDir())
		require.Error(t, err)
		assert.NotErrorIs(t, err, fs.ErrNotExist)
		assert.Equal(t, userConfig{}, cfg)
	})
	t.Run("remove a non-empty directory", func(t *testing.T) {
		path := t.TempDir()
		keep := filepath.Join(path, "keep")
		require.NoError(t, os.WriteFile(keep, nil, 0o644))
		require.Error(t, writeUserConfig(path, userConfig{}))
		assert.FileExists(t, keep)
	})
	t.Run("parent is a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, []byte("mine"), 0o644))
		require.Error(t, writeUserConfig(filepath.Join(file, "drugox", "config.toml"), userConfig{Lang: "en"}))
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.Equal(t, "mine", string(data), "the file is not touched")
	})
}

func TestShowLangSource(t *testing.T) {
	tests := []struct {
		name    string
		vars    map[string]string
		osLangs []string
		want    string
	}{
		{name: "environment variable", vars: map[string]string{langEnvVar: "en"}, osLangs: []string{"zh-CN"}, want: "Language: en (the DRUGOX_LANG environment variable)"},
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
		env.configPath = func() (string, error) { return "", errNoDir }
		_, err := runWithEnv(t, env, "lang", "set", "en")
		require.ErrorIs(t, err, errNoDir)
		assert.EqualError(t, err, "cannot find the user config directory: no config dir")
	})
	t.Run("broken config file", func(t *testing.T) {
		env := testLangEnv(t, nil)
		path, err := env.configPath()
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
		env.configPath = func() (string, error) { return path, nil }
		_, err := runWithEnv(t, env, "lang", "set", "en")
		require.ErrorIs(t, err, fs.ErrPermission)
		assert.NoFileExists(t, path)
	})
}

func TestLangUnsetErrors(t *testing.T) {
	t.Run("no user config directory", func(t *testing.T) {
		errNoDir := errors.New("no config dir")
		env := testLangEnv(t, nil)
		env.configPath = func() (string, error) { return "", errNoDir }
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
		env.configPath = func() (string, error) { return path, nil }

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

	for _, lang := range supportedLanguages[1:] {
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
