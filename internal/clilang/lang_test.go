package clilang

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlang/extract"
)

// testEnv 返回一个 Env：环境变量是 vars，系统语言是 osLangs，用户配置文件放在临时目录里。
func testEnv(t *testing.T, vars map[string]string, osLangs ...string) Env {
	t.Helper()
	path := filepath.Join(t.TempDir(), "drugox", "config.toml")
	return Env{
		Getenv:      func(k string) string { return vars[k] },
		ConfigPath:  func() (string, error) { return path, nil },
		OSLanguages: func() []string { return osLangs },
	}
}

// saveLang 把 lang 作为保存的默认语言写进 env 的用户配置文件。
func saveLang(t *testing.T, env Env, lang string) {
	t.Helper()
	path, err := env.ConfigPath()
	require.NoError(t, err)
	require.NoError(t, WriteUserConfig(path, UserConfig{Lang: lang}))
}

// isolateUserConfig 把用户配置目录指到临时目录（各平台 os.UserConfigDir 读的环境变量都改掉），
// 清掉 DRUGOX_LANG，返回此时的用户配置文件路径。确认路径在临时目录里，保证测试不会碰到真实的用户配置。
func isolateUserConfig(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	t.Setenv(EnvVar, "")
	path, err := UserConfigPath()
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(path, home+string(filepath.Separator)), "the user config %s must be inside the temporary home %s", path, home)
	return path
}

func TestFlag(t *testing.T) {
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
			got, ok := Flag(tt.args)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestMatch(t *testing.T) {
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
			got, ok := Match(tt.prefs...)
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

func TestSelect(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		vars       map[string]string
		saved      string
		osLangs    []string
		want       string
		wantSource Source
		check      func(t *testing.T, s Selection)
	}{
		{name: "nothing set", want: "en", wantSource: SourceDefault},
		{name: "OS settings", osLangs: []string{"zh-Hans-CN", "en"}, want: "zh-CN", wantSource: SourceSystem},
		{name: "locale before OS settings", vars: map[string]string{"LANG": "en_US.UTF-8"}, osLangs: []string{"zh-Hans-CN"}, want: "en", wantSource: SourceSystem},
		{name: "unsupported locale falls through to OS settings", vars: map[string]string{"LANG": "fr_FR.UTF-8"}, osLangs: []string{"zh-Hans-CN"}, want: "zh-CN", wantSource: SourceSystem},
		{name: "unsupported system language", vars: map[string]string{"LANG": "ja_JP.UTF-8"}, osLangs: []string{"zh-Hant-TW"}, want: "en", wantSource: SourceDefault},
		{name: "saved before system", saved: "en", vars: map[string]string{"LANG": "zh_CN.UTF-8"}, want: "en", wantSource: SourceSaved},
		{name: "env before saved", saved: "en", vars: map[string]string{EnvVar: "zh-CN"}, want: "zh-CN", wantSource: SourceEnv},
		{name: "flag before env", args: []string{"--lang", "en"}, vars: map[string]string{EnvVar: "zh-CN"}, want: "en", wantSource: SourceFlag},
		{
			name: "bad flag is recorded and skipped", args: []string{"--lang=fr"}, vars: map[string]string{EnvVar: "zh_CN"},
			want: "zh-CN", wantSource: SourceEnv,
			check: func(t *testing.T, s Selection) { assert.Equal(t, "fr", s.BadFlag) },
		},
		{
			name: "bad env is recorded and skipped", vars: map[string]string{EnvVar: "klingon"}, saved: "zh-CN",
			want: "zh-CN", wantSource: SourceSaved,
			check: func(t *testing.T, s Selection) { assert.Equal(t, "klingon", s.BadEnv) },
		},
		{
			name: "bad saved language is recorded and skipped", saved: "fr", osLangs: []string{"zh-CN"},
			want: "zh-CN", wantSource: SourceSystem,
			check: func(t *testing.T, s Selection) {
				assert.Equal(t, "fr", s.Saved)
				assert.Equal(t, "fr", s.BadSaved)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := testEnv(t, tt.vars, tt.osLangs...)
			if tt.saved != "" {
				saveLang(t, env, tt.saved)
			}
			s := Select(tt.args, env)
			assert.Equal(t, tt.want, s.Lang)
			assert.Equal(t, tt.wantSource, s.Source)
			assert.NoError(t, s.ConfigErr)
			if tt.check != nil {
				tt.check(t, s)
			}
		})
	}
}

func TestSelectBrokenConfig(t *testing.T) {
	env := testEnv(t, nil, "zh-CN")
	path, err := env.ConfigPath()
	require.NoError(t, err)
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	require.NoError(t, os.WriteFile(path, []byte("lang = "), 0o644))

	s := Select(nil, env)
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

	cfg, err := ReadUserConfig(path)
	require.NoError(t, err, "a missing file is the zero config")
	assert.Equal(t, UserConfig{}, cfg)

	require.NoError(t, WriteUserConfig(path, UserConfig{Lang: "zh-CN"}))
	cfg, err = ReadUserConfig(path)
	require.NoError(t, err)
	assert.Equal(t, "zh-CN", cfg.Lang)

	require.NoError(t, WriteUserConfig(path, UserConfig{}))
	assert.NoFileExists(t, path, "the zero config removes the file")
	require.NoError(t, WriteUserConfig(path, UserConfig{}), "removing a missing file is not an error")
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
		path, err := UserConfigPath()
		require.Error(t, err)
		assert.Empty(t, path)
	})
}

func TestUserConfigErrors(t *testing.T) {
	t.Run("read a directory", func(t *testing.T) {
		cfg, err := ReadUserConfig(t.TempDir())
		require.Error(t, err)
		assert.NotErrorIs(t, err, fs.ErrNotExist)
		assert.Equal(t, UserConfig{}, cfg)
	})
	t.Run("remove a non-empty directory", func(t *testing.T) {
		path := t.TempDir()
		keep := filepath.Join(path, "keep")
		require.NoError(t, os.WriteFile(keep, nil, 0o644))
		require.Error(t, WriteUserConfig(path, UserConfig{}))
		assert.FileExists(t, keep)
	})
	t.Run("parent is a file", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), "file")
		require.NoError(t, os.WriteFile(file, []byte("mine"), 0o644))
		require.Error(t, WriteUserConfig(filepath.Join(file, "drugox", "config.toml"), UserConfig{Lang: "en"}))
		data, err := os.ReadFile(file)
		require.NoError(t, err)
		assert.Equal(t, "mine", string(data), "the file is not touched")
	})
}

func TestDefaultEnv(t *testing.T) {
	path := isolateUserConfig(t)
	t.Setenv(EnvVar, "zh-CN")

	env := DefaultEnv()
	assert.Equal(t, "zh-CN", env.Getenv(EnvVar))
	got, err := env.ConfigPath()
	require.NoError(t, err)
	assert.Equal(t, path, got)
	assert.NotNil(t, env.OSLanguages)
	assert.Equal(t, Selection{Lang: "zh-CN", Source: SourceEnv, ConfigPath: path}, Select(nil, env))
}

func TestNewContext(t *testing.T) {
	t.Run("own translations", func(t *testing.T) {
		ctx, err := NewContext("zh-CN")
		require.NoError(t, err)
		assert.Equal(t, "用法：", mlang.T(ctx, "Usage:"))
	})
	t.Run("caller translations override", func(t *testing.T) {
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "zh-CN.toml"), []byte("[\"Usage:\"]\nother = \"怎么用：\"\n[Hello]\nother = \"你好\"\n"), 0o644))
		ctx, err := NewContext("zh-CN", os.DirFS(dir))
		require.NoError(t, err)
		assert.Equal(t, "怎么用：", mlang.T(ctx, "Usage:"))
		assert.Equal(t, "你好", mlang.T(ctx, "Hello"))
		assert.Equal(t, "参数：", mlang.T(ctx, "Flags:"), "the other texts of this package are kept")

		ctx, err = NewContext(SourceLanguage, os.DirFS(dir))
		require.NoError(t, err)
		assert.Equal(t, "Usage:", mlang.T(ctx, "Usage:"))
	})
	t.Run("caller translations missing", func(t *testing.T) {
		ctx, err := NewContext(SourceLanguage, os.DirFS(filepath.Join(t.TempDir(), "missing")))
		require.ErrorIs(t, err, fs.ErrNotExist)
		assert.Nil(t, ctx)
	})
	t.Run("invalid supported language", func(t *testing.T) {
		// 支持的语言写错时 mlang.New 校验失败。改的是包级变量，测试结束时恢复
		saved := Supported
		Supported = []string{SourceLanguage, "not a language"}
		t.Cleanup(func() { Supported = saved })

		ctx, err := NewContext(SourceLanguage)
		require.ErrorContains(t, err, `lang.languages[1]: mlang: invalid language "not a language"`)
		assert.Nil(t, ctx)
	})
}

// TestTranslationsComplete 检查本包的每段文字在每种语言里都有译文，翻译文件里也没有代码不再使用的条目。
func TestTranslationsComplete(t *testing.T) {
	msgs, warnings, err := extract.Scan(".")
	require.NoError(t, err)
	assert.Empty(t, warnings, "every text is a string literal")
	require.NotEmpty(t, msgs)

	for _, lang := range Supported[1:] {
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
