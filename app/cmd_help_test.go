package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestHelpOfMissingCommands 检查帮助指向不存在的命令时报未知命令：没有挂上的命令、拼错的命令带 --help，
// 分组命令后面跟了未知的子命令，help 命令后面跟了未知的命令。
func TestHelpOfMissingCommands(t *testing.T) {
	if allCommands {
		t.Skip("built with drugox_app_all_commands, every built-in command is mounted")
	}
	only := Options{BuiltinCommands: []string{"job", "version"}}
	tests := []struct {
		args []string
		want string // 错误信息，ROOT 换成根命令的名字；空表示显示帮助
	}{
		{args: []string{"--help"}},
		{args: []string{"job", "--help"}},
		{args: []string{"job", "run", "--help"}},
		{args: []string{"job"}},
		{args: []string{"help", "job", "list"}},
		{args: []string{"serve", "--help"}, want: `unknown command "serve" for "ROOT"`},
		{args: []string{"migrate", "up", "-h"}, want: `unknown command "migrate" for "ROOT"`},
		{args: []string{"bogus", "--help"}, want: `unknown command "bogus" for "ROOT"`},
		{args: []string{"job", "bogus"}, want: `unknown command "bogus" for "ROOT job"`},
		{args: []string{"job", "list", "all", "--help"}, want: `unknown command "all" for "ROOT job list"`},
		{args: []string{"help", "serve"}, want: `unknown command "serve" for "ROOT"`},
	}
	for _, tt := range tests {
		out, _, err := executeOptions(t, testContext(t), only, tt.args...)
		if tt.want == "" {
			require.NoError(t, err, tt.args)
			assert.Contains(t, out, "Usage:", tt.args)
			continue
		}
		root := filepath.Base(os.Args[0]) // 根命令的名字是程序名
		assert.EqualError(t, err, strings.ReplaceAll(tt.want, "ROOT", root), tt.args)
		assert.Empty(t, out, tt.args)
	}
}
