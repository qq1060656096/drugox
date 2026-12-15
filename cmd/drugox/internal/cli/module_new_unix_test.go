//go:build unix

package cli

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"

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

func TestModuleNewRollsBack(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	dir := newProject(t)
	main := readText(t, dir, "cmd/app/main.go")
	// 迁移目录不可写：模块目录已经改名过去之后，放迁移文件时失败
	migrations := filepath.Join(dir, "migrations", "business")
	require.NoError(t, os.MkdirAll(migrations, 0o755))
	require.NoError(t, os.Chmod(migrations, 0o555))
	t.Cleanup(func() { _ = os.Chmod(migrations, 0o755) })

	_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.NoDirExists(t, filepath.Join(dir, "internal/module/product"), "the module directory is removed")
	assert.Equal(t, main, readText(t, dir, "cmd/app/main.go"))
	entries, err := os.ReadDir(filepath.Join(dir, ".drugox/tmp"))
	require.NoError(t, err)
	assert.Empty(t, entries, "the stage directory is removed")
	assert.NoFileExists(t, filepath.Join(dir, pendingDir, "module-product.json"), "the record is removed after a rollback")

	require.NoError(t, os.Chmod(migrations, 0o755))
	_, err = moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.NoError(t, err, "it works once the directory is writable")
}
