package cli

import (
	"bytes"
	"embed"
	"runtime/debug"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
)

// useTranslationFiles 在测试期间把内嵌的翻译文件换成 files，结束时恢复。
// 改的是包级变量，用它的测试不能并行。
func useTranslationFiles(t *testing.T, files embed.FS) {
	t.Helper()
	saved := translationFiles
	translationFiles = files
	t.Cleanup(func() { translationFiles = saved })
}

func TestRun(t *testing.T) {
	path := isolateUserConfig(t)
	version := Version()
	require.NotEmpty(t, version)

	t.Run("version", func(t *testing.T) {
		var out, errOut bytes.Buffer
		code := Run([]string{"--lang", "en", "version"}, &out, &errOut)
		require.Equal(t, 0, code, errOut.String())
		assert.True(t, strings.HasPrefix(out.String(), "drugox "+version+" ("), "prints the version of this build: %s", out.String())
		assert.Empty(t, errOut.String())
	})

	t.Run("process environment", func(t *testing.T) {
		// Run 读的是进程的环境变量和 userConfigPath 指向的用户配置文件
		require.NoError(t, clilang.WriteUserConfig(path, clilang.UserConfig{Lang: "zh-CN"}))
		t.Setenv(clilang.EnvVar, "en")
		var out, errOut bytes.Buffer
		code := Run([]string{"lang"}, &out, &errOut)
		require.Equal(t, 0, code, errOut.String())
		assert.Contains(t, out.String(), "Language: en (the DRUGOX_LANG environment variable)")
		assert.Contains(t, out.String(), "Saved default: zh-CN (in "+path+")")
	})
}

func TestVersionBuildInfo(t *testing.T) {
	tests := []struct {
		name string
		info *debug.BuildInfo // readBuildInfo 的返回值
		ok   bool
		want string
	}{
		{name: "release", info: &debug.BuildInfo{Main: debug.Module{Version: "v0.1.0"}}, ok: true, want: "v0.1.0"},
		{name: "no main version", info: &debug.BuildInfo{}, ok: true, want: "(devel)"},
		{name: "no build info", want: "(devel)"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saved := readBuildInfo
			t.Cleanup(func() { readBuildInfo = saved })
			readBuildInfo = func() (*debug.BuildInfo, bool) { return tt.info, tt.ok }
			assert.Equal(t, tt.want, Version())
		})
	}
}

func TestExecuteNoArgs(t *testing.T) {
	out, errOut, code := execCLI(t, testLangEnv(t, nil))
	require.Equal(t, 0, code)
	assert.Empty(t, errOut)
	assert.Contains(t, out, "drugox is the command line of the drugox scaffold", "the root command prints its help")
	assert.Contains(t, out, "Available Commands:")
}

// TestExecuteCompletion 检查 completion 命令显示在根命令的命令列表里，能生成补全脚本，补全能列出子命令。
func TestExecuteCompletion(t *testing.T) {
	out, _, code := execCLI(t, testLangEnv(t, nil), "--help")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "completion  Generate the autocompletion script for the specified shell", "completion is listed in the help")

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		out, errOut, code := execCLI(t, testLangEnv(t, nil), "completion", shell)
		require.Equal(t, 0, code, shell)
		assert.Empty(t, errOut, shell)
		assert.Contains(t, out, "drugox", "the %s script completes drugox", shell)
	}

	out, _, code = execCLI(t, testLangEnv(t, nil), "__complete", "module", "")
	require.Equal(t, 0, code)
	assert.Contains(t, out, "new\t", "module new is completed")
}

func TestVersionFlag(t *testing.T) {
	env := testLangEnv(t, nil)
	want, _, code := execCLI(t, env, "version")
	require.Equal(t, 0, code)
	require.True(t, strings.HasPrefix(want, "drugox v0.1.0 ("), want)

	for _, args := range [][]string{{"-v"}, {"--version"}, {"--lang", "zh-CN", "-v"}, {"-v", "--lang", "zh-CN"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, errOut, code := execCLI(t, env, args...)
			require.Equal(t, 0, code, errOut)
			assert.Equal(t, want, out, "prints the same line as drugox version, untranslated")
			assert.Empty(t, errOut)
		})
	}

	t.Run("listed in the help of the root command only", func(t *testing.T) {
		out, _, code := execCLI(t, env, "--help")
		require.Equal(t, 0, code)
		assert.Contains(t, out, "-v, --version")
		assert.Contains(t, out, "print the version, same as drugox version")

		out, _, code = execCLI(t, env, "profile", "--help")
		require.Equal(t, 0, code)
		assert.NotContains(t, out, "--version")
	})

	t.Run("translated help", func(t *testing.T) {
		out, _, code := execCLI(t, env, "--lang", "zh-CN", "--help")
		require.Equal(t, 0, code)
		assert.Contains(t, out, "-v, --version")
		assert.NotContains(t, out, "print the version, same as drugox version")
	})

	t.Run("an unknown command is still an error", func(t *testing.T) {
		out, errOut, code := execCLI(t, env, "-v", "bogus")
		assert.Equal(t, 1, code)
		assert.Empty(t, out)
		assert.Contains(t, errOut, `Error: unknown command "bogus" for "drugox"`)
	})

	t.Run("not a flag of the subcommands", func(t *testing.T) {
		out, errOut, code := execCLI(t, env, "profile", "-v")
		assert.Equal(t, 1, code)
		assert.Empty(t, out)
		assert.Contains(t, errOut, "unknown shorthand flag: 'v' in -v")
	})
}

func TestExecuteUnknownSubcommand(t *testing.T) {
	tests := []struct {
		name    string
		args    []string
		wantErr string
		suggest string // 建议的相近命令，为空时不应有建议
	}{
		{name: "command without subcommands", args: []string{"version", "extra"}, wantErr: `Error: unknown command "extra" for "drugox version"`},
		{name: "unknown profile subcommand", args: []string{"profile", "lis"}, wantErr: `Error: unknown command "lis" for "drugox profile"`, suggest: "list"},
		{name: "profile list takes no arguments", args: []string{"profile", "list", "extra"}, wantErr: `Error: unknown command "extra" for "drugox profile list"`},
		{name: "suggests a subcommand", args: []string{"lang", "sett"}, wantErr: `Error: unknown command "sett" for "drugox lang"`, suggest: "set"},
		{name: "suggests module for make", args: []string{"make", "module", "x"}, wantErr: `Error: unknown command "make" for "drugox"`, suggest: "module"},
		{name: "unknown module subcommand", args: []string{"module", "neww"}, wantErr: `Error: unknown command "neww" for "drugox module"`, suggest: "new"},
		{name: "unknown shell", args: []string{"completion", "invalidshell"}, wantErr: `Error: unknown command "invalidshell" for "drugox completion"`},
		{name: "misspelled shell", args: []string{"completion", "zhs"}, wantErr: `Error: unknown command "zhs" for "drugox completion"`, suggest: "zsh"},
		{name: "unknown command with --help", args: []string{"bogus", "--help"}, wantErr: `Error: unknown command "bogus" for "drugox"`},
		{name: "help for an unknown command", args: []string{"help", "bogus"}, wantErr: `Error: unknown command "bogus" for "drugox"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errOut, code := execCLI(t, testLangEnv(t, nil), tt.args...)
			assert.Equal(t, 1, code)
			assert.Empty(t, out, "the command does not run")
			assert.Contains(t, errOut, tt.wantErr)
			if tt.suggest != "" {
				assert.Contains(t, errOut, "Did you mean this?\n\t"+tt.suggest+"\n")
			} else {
				assert.NotContains(t, errOut, "Did you mean this?")
			}
		})
	}
}

func TestExecuteTranslationsFail(t *testing.T) {
	// 空的 embed.FS 里没有 translations 目录，加载翻译失败
	useTranslationFiles(t, embed.FS{})

	out, errOut, code := execCLI(t, testLangEnv(t, nil), "version")
	assert.Equal(t, 1, code)
	assert.Empty(t, out, "the command does not run")
	assert.True(t, strings.HasPrefix(errOut, "Error: load translations: mlang: load: "), "the error is printed untranslated: %s", errOut)
	assert.Contains(t, errOut, "file does not exist")
}

func TestExecuteBadSavedLanguage(t *testing.T) {
	env := testLangEnv(t, nil)
	saveLang(t, env, "fr")
	path, err := env.ConfigPath()
	require.NoError(t, err)

	out, errOut, code := execCLI(t, env, "version")
	assert.Equal(t, 0, code, "the command still runs")
	assert.Contains(t, out, "drugox v0.1.0")
	assert.Contains(t, errOut, "Warning: ignoring the saved default language fr in "+path+": unsupported language; run drugox lang set to change it")
}
