package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// source 是测试用的 Go 源文件：两段可提取的文字，第 12 行的原文不是字面量，扫描时给出警告。
const source = `package ui

import (
	"context"

	"github.com/qq1060656096/drugox/mlang"
)

func texts(ctx context.Context, msg string) {
	_ = mlang.T(ctx, "Hello")
	_ = mlang.T(ctx, "Bye")
	_ = mlang.T(ctx, msg)
}
`

// zhCN 是已有的翻译文件："Hello" 已经翻译，"Old" 代码里不再使用。
const zhCN = `[Hello]
other = "你好"

[Old]
other = "旧"
`

// zhCNPath 是翻译文件相对工作目录的路径，也是 run 输出里的文件名。
var zhCNPath = filepath.Join("translations", "zh-CN.toml")

// chdirWith 在新建的临时目录里写入 files（/ 分隔的相对路径 → 内容），并把当前目录切换过去。
func chdirWith(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, files)
	t.Chdir(dir)
	return dir
}

// writeFiles 在目录 dir 下写入 files（/ 分隔的相对路径 → 内容），按需创建上级目录。
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, data := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
		require.NoError(t, os.WriteFile(path, []byte(data), 0o644))
	}
}

// capture 执行 f，返回期间写到 os.Stdout 和 os.Stderr 的内容。
// 替换的是进程的标准输出，用它的测试不能并行。
func capture(t *testing.T, f func()) (stdout, stderr string) {
	t.Helper()
	dir := t.TempDir()
	outFile, err := os.Create(filepath.Join(dir, "stdout"))
	require.NoError(t, err)
	errFile, err := os.Create(filepath.Join(dir, "stderr"))
	require.NoError(t, err)
	func() {
		oldOut, oldErr := os.Stdout, os.Stderr
		os.Stdout, os.Stderr = outFile, errFile
		defer func() { os.Stdout, os.Stderr = oldOut, oldErr }()
		f()
	}()
	require.NoError(t, outFile.Close())
	require.NoError(t, errFile.Close())
	out, err := os.ReadFile(outFile.Name())
	require.NoError(t, err)
	errOut, err := os.ReadFile(errFile.Name())
	require.NoError(t, err)
	return string(out), string(errOut)
}

// readTranslations 读取翻译文件 path，返回 ID → 字段 → 值。
func readTranslations(t *testing.T, path string) map[string]map[string]string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	var file map[string]map[string]string
	require.NoError(t, toml.Unmarshal(data, &file))
	return file
}

// checkUpdated 检查 zhCN 按 source 更新后的结果：保留已有译文，新文字写空值占位，删掉不再使用的条目。
func checkUpdated(t *testing.T, path string) {
	t.Helper()
	assert.Equal(t, map[string]map[string]string{
		"Bye":   {"other": ""},
		"Hello": {"other": "你好"},
	}, readTranslations(t, path))
}

func TestRun(t *testing.T) {
	t.Run("updates every translation file", func(t *testing.T) {
		chdirWith(t, map[string]string{
			"ui.go":                   source,
			"translations/zh-CN.toml": zhCN,
			"translations/README.md":  "not a translation file\n",
		})
		var err error
		stdout, stderr := capture(t, func() { err = run() })
		require.NoError(t, err)
		assert.Equal(t, zhCNPath+": {Added:1 Kept:1 Obsolete:1 Pruned:1}\n", stdout)
		assert.Contains(t, stderr, "warning: ui.go:12:")
		assert.Contains(t, stderr, "is not a string literal")
		checkUpdated(t, zhCNPath)
	})
	t.Run("no translation files", func(t *testing.T) {
		dir := chdirWith(t, map[string]string{"ui.go": source})
		var err error
		stdout, _ := capture(t, func() { err = run() })
		require.NoError(t, err)
		assert.Empty(t, stdout)
		assert.NoDirExists(t, filepath.Join(dir, "translations"), "no translation file is created")
	})
}

func TestRunErrors(t *testing.T) {
	tests := []struct {
		name    string
		files   map[string]string
		wantErr string
	}{
		{
			name:    "syntax error",
			files:   map[string]string{"ui.go": "package ui\n\nfunc {\n", "translations/zh-CN.toml": zhCN},
			wantErr: "extract: ui.go:3:",
		},
		{
			name:    "broken translation file",
			files:   map[string]string{"ui.go": source, "translations/zh-CN.toml": "[Hello\n"},
			wantErr: "extract: parse " + zhCNPath + ":",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			chdirWith(t, tt.files)
			var err error
			stdout, _ := capture(t, func() { err = run() })
			require.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, stdout, "no file is reported as written")
			data, err := os.ReadFile(zhCNPath)
			require.NoError(t, err)
			assert.Equal(t, tt.files["translations/zh-CN.toml"], string(data), "the translation file is not changed")
		})
	}
}

func TestMainUpdates(t *testing.T) {
	chdirWith(t, map[string]string{"ui.go": source, "translations/zh-CN.toml": zhCN})
	stdout, _ := capture(t, main)
	assert.Equal(t, zhCNPath+": {Added:1 Kept:1 Obsolete:1 Pruned:1}\n", stdout)
	checkUpdated(t, zhCNPath)
}

// mainEnv 设置为 1 时，TestMainExitsOnError 在子进程里直接执行 main，由 main 退出进程。
const mainEnv = "LANGUPDATE_TEST_MAIN"

func TestMainExitsOnError(t *testing.T) {
	if os.Getenv(mainEnv) == "1" {
		main()
		return
	}
	// 在子进程里执行本测试二进制：main 出错时调用 os.Exit(1)，不能在测试进程里执行。
	// go test -cover 设置的 GOCOVERDIR 会传给子进程，子进程的覆盖率数据也会合并进结果。
	exe, err := os.Executable()
	require.NoError(t, err)
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"ui.go": "package ui\n\nfunc {\n", "translations/zh-CN.toml": zhCN})

	cmd := exec.CommandContext(t.Context(), exe, "-test.run=^TestMainExitsOnError$")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), mainEnv+"=1")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()

	var exitErr *exec.ExitError
	require.ErrorAs(t, err, &exitErr, "stdout: %s\nstderr: %s", stdout.String(), stderr.String())
	assert.Equal(t, 1, exitErr.ExitCode())
	assert.Contains(t, stderr.String(), "langupdate: extract: ui.go:3:")
	assert.NotContains(t, stdout.String(), "PASS", "the process exits before the test finishes")
	data, err := os.ReadFile(filepath.Join(dir, zhCNPath))
	require.NoError(t, err)
	assert.Equal(t, zhCN, string(data), "the translation file is not changed")
}
