//go:build unix

package cli

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// withUmask 在进程的 umask 为 mask 时执行 f，之后恢复原来的 umask。
// umask 是整个进程的设置，用它的测试不能并行，f 里也不要新建测试用的临时目录。
func withUmask(mask int, f func()) {
	old := syscall.Umask(mask)
	defer syscall.Umask(old)
	f()
}

// chdirUnsearchable 把当前目录切换到一个新建的、权限为 0 的目录，在里面 os.Getwd 和相对路径的 filepath.Abs 会失败：
// t.Chdir 设置了 PWD，os.Getwd 要先 stat "."，没有目录的搜索权限时出错。
// root 不受权限限制，os.Getwd 仍然成功时跳过测试。目录的权限和当前目录在测试结束时恢复。
func chdirUnsearchable(t *testing.T) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	t.Chdir(dir)
	require.NoError(t, os.Chmod(dir, 0))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if _, err := os.Getwd(); err == nil {
		t.Skip("os.Getwd does not fail in a directory without search permission")
	}
}

func TestNewReplaceNoWorkingDir(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	chdirUnsearchable(t)

	// 相对路径的 --replace 要用当前目录转成绝对路径
	_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--replace", "../drugox", "--no-tidy")
	require.ErrorIs(t, err, fs.ErrPermission)
	assert.NotContains(t, err.Error(), "no go.mod", "the error is not reported as a missing go.mod")
	assert.NoDirExists(t, dir, "nothing is generated")
}

func TestNewGenerateFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	opts := newOptions{ModulePath: "example.com/demo", NoTidy: true}

	t.Run("created directory is removed", func(t *testing.T) {
		// umask 去掉写权限：本命令建出的目录不可写，写第一个文件时失败
		opts := opts
		opts.Dir = filepath.Join(t.TempDir(), "demo")
		var err error
		withUmask(0o222, func() { err = runNew(t.Context(), io.Discard, io.Discard, opts, false, "v0.1.0", time.Now()) })
		require.ErrorIs(t, err, fs.ErrPermission)
		var pe *fs.PathError
		require.ErrorAs(t, err, &pe)
		assert.True(t, strings.HasPrefix(pe.Path, opts.Dir+string(filepath.Separator)), "fails inside the created directory: %s", pe.Path)
		assert.NoDirExists(t, opts.Dir, "the half-generated project is removed")
	})
	t.Run("existing directory is kept", func(t *testing.T) {
		opts := opts
		opts.Dir = readOnlyDir(t)
		err := runNew(t.Context(), io.Discard, io.Discard, opts, false, "v0.1.0", time.Now())
		require.ErrorIs(t, err, fs.ErrPermission)
		assert.DirExists(t, opts.Dir, "a directory the command did not create is not removed")
		assert.Empty(t, listFiles(t, opts.Dir))
	})
}
