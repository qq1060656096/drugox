package cli

import (
	"io"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
)

func TestModuleCommandHelp(t *testing.T) {
	// 不带子命令时打印帮助，列出 new
	out, errOut, code := execCLI(t, testLangEnv(t, nil), "module")
	require.Equal(t, 0, code)
	assert.Empty(t, errOut)
	assert.Contains(t, out, "Manage the modules of the current project")
	assert.Contains(t, out, "Available Commands:")
	assert.Contains(t, out, "new ", "the new subcommand is listed")
}

// TestHelpUsesInstalledCommand 检查各个命令的帮助里直接写 drugox，不写 go tool drugox：看帮助的人已经装好了 drugox。
// 只有版本和项目不一致的报错让人改用 go tool drugox。
func TestHelpUsesInstalledCommand(t *testing.T) {
	root := newRootCommand(t.Context(), "v0.1.0", clilang.Selection{Lang: clilang.SourceLanguage}, testLangEnv(t, nil), io.Discard, io.Discard)
	var paths [][]string
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		paths = append(paths, strings.Fields(cmd.CommandPath())[1:])
		for _, c := range cmd.Commands() {
			walk(c)
		}
	}
	walk(root)
	require.Greater(t, len(paths), 10, "all the commands are checked")

	for _, lang := range []string{"en", "zh-CN"} {
		for _, path := range paths {
			out, errOut, code := execCLI(t, testLangEnv(t, nil), append(path, "--help", "--lang", lang)...)
			require.Equal(t, 0, code, "%v: %s", path, errOut)
			assert.NotContains(t, out, "go tool", "%s help of drugox %s", lang, strings.Join(path, " "))
		}
	}
}
