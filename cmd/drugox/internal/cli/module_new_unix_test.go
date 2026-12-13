//go:build unix

package cli

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModuleNewNoWorkingDir(t *testing.T) {
	chdirUnsearchable(t)
	out, err := run(t, "v0.1.0", "module", "new", "order_item")
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.NotContains(t, err.Error(), "go.mod not found", "the error is not reported as a missing go.mod")
	assert.Empty(t, out)
}

func TestModuleNewCopyFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := newProject(t, "hello")
	target := filepath.Join(dir, "internal", "module", "order_item")
	opts := moduleNewOptions{Name: "order_item", Profile: "hello", Dir: "internal/module"}

	// umask 去掉写权限：本命令建出的模块目录不可写，写第一个文件时失败
	var err error
	withUmask(0o222, func() { err = runModuleNew(t.Context(), io.Discard, dir, opts, time.Now()) })
	require.ErrorIs(t, err, fs.ErrPermission)
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.True(t, strings.HasPrefix(pe.Path, target+string(filepath.Separator)), "fails inside the created module directory: %s", pe.Path)
	assert.NoDirExists(t, target, "the half-generated module is removed")
	assert.DirExists(t, filepath.Join(dir, "internal", "module", "hello"), "the rest of the project is kept")
}
