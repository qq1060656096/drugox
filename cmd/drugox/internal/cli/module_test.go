package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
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
