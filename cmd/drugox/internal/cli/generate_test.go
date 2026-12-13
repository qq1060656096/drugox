package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// errFault 是 faultFS 注入的错误。
var errFault = errors.New("injected fault")

// faultFS 包装 files，在指定的路径上返回 errFault：打开文件 openErr、读目录 readDirErr、
// 取条目 infoErr 的 Info 时出错，其他操作照常交给 files。路径都是 / 分隔的相对路径，为空表示不注入。
// 只实现 fs.FS 和 fs.ReadDirFS，fs.ReadFile、fs.Stat 等都要经过 Open。
type faultFS struct {
	files      fstest.MapFS
	openErr    string
	readDirErr string
	infoErr    string
}

func (f faultFS) Open(name string) (fs.File, error) {
	if name == f.openErr {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errFault}
	}
	return f.files.Open(name)
}

func (f faultFS) ReadDir(name string) ([]fs.DirEntry, error) {
	if name == f.readDirErr {
		return nil, &fs.PathError{Op: "readdir", Path: name, Err: errFault}
	}
	entries, err := f.files.ReadDir(name)
	for i, e := range entries {
		if path.Join(name, e.Name()) == f.infoErr {
			entries[i] = faultEntry{e}
		}
	}
	return entries, err
}

// faultEntry 是 Info 返回 errFault 的目录条目。
type faultEntry struct{ fs.DirEntry }

func (faultEntry) Info() (fs.FileInfo, error) { return nil, errFault }

func TestCopyTree(t *testing.T) {
	src := fstest.MapFS{
		"bin/run.sh":   {Data: []byte("echo hello\n"), Mode: 0o755},
		"hello.go":     {Data: []byte("package hello\n")},
		"logo.png":     {Data: []byte("hello")},
		"profile.yaml": {Data: []byte("name: hello\n")},
	}
	r := strings.NewReplacer("hello", "world")
	rename := func(name string) string {
		if name == "profile.yaml" {
			return ""
		}
		return r.Replace(name)
	}
	dst := t.TempDir()
	written, err := copyTree(dst, src, rename, r)
	require.NoError(t, err)
	assert.Equal(t, []string{"bin/run.sh", "world.go", "logo.png"}, written, "renamed targets in source order, skipped files left out")
	assert.ElementsMatch(t, written, listFiles(t, dst))

	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dst, name))
		require.NoError(t, err)
		return string(data)
	}
	assert.Equal(t, "package world\n", read("world.go"), "text files are replaced")
	assert.Equal(t, "echo hello\n", read("bin/run.sh"), "other files are copied as is")
	assert.Equal(t, "hello", read("logo.png"))

	if runtime.GOOS != "windows" {
		for name, want := range map[string]fs.FileMode{"bin/run.sh": 0o755, "world.go": 0o644} {
			info, err := os.Stat(filepath.Join(dst, name))
			require.NoError(t, err)
			assert.Equal(t, want, info.Mode().Perm(), name)
		}
	}
}

// TestCopyTreeFormatsGo 检查替换导入路径后按新路径排序，且不会改动非 Go 文件的格式。
func TestCopyTreeFormatsGo(t *testing.T) {
	const source = "package demo\n\nimport (\n\t\"github.com/acme/lib\"\n\t\"github.com/acme/template/biz\"\n)\n"
	src := fstest.MapFS{
		"demo.go":   {Data: []byte(source)},
		"README.md": {Data: []byte(source)},
	}
	dst := t.TempDir()
	r := strings.NewReplacer("github.com/acme/template", "example.com/demo")
	_, err := copyTree(dst, src, func(name string) string { return name }, r)
	require.NoError(t, err)
	code, err := os.ReadFile(filepath.Join(dst, "demo.go"))
	require.NoError(t, err)
	assert.Equal(t, "package demo\n\nimport (\n\t\"example.com/demo/biz\"\n\t\"github.com/acme/lib\"\n)\n", string(code))
	doc, err := os.ReadFile(filepath.Join(dst, "README.md"))
	require.NoError(t, err)
	assert.Equal(t, r.Replace(source), string(doc))
}

// TestCopyTreeInvalidGo 检查格式化失败时报告目标文件名且不写入该文件。
func TestCopyTreeInvalidGo(t *testing.T) {
	src := fstest.MapFS{"demo.go": {Data: []byte("package demo\nfunc {\n")}}
	dst := t.TempDir()
	r := strings.NewReplacer("demo", "shop")
	written, err := copyTree(dst, src, r.Replace, r)
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	assert.Equal(t, "format", pe.Op)
	assert.Equal(t, "shop.go", pe.Path)
	assert.Empty(t, written)
	assert.NoFileExists(t, filepath.Join(dst, "shop.go"))
}

func TestCopyTreeKeepsExistingFiles(t *testing.T) {
	dst := t.TempDir()
	mine := filepath.Join(dst, "b.go")
	require.NoError(t, os.WriteFile(mine, []byte("mine"), 0o644))
	src := fstest.MapFS{
		"a.go": {Data: []byte("package a\n")},
		"b.go": {Data: []byte("package b\n")},
	}

	written, err := copyTree(dst, src, func(name string) string { return name }, strings.NewReplacer())
	require.ErrorIs(t, err, fs.ErrExist)
	assert.Equal(t, []string{"a.go"}, written, "files before the conflict are reported")
	data, err := os.ReadFile(mine)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data), "the existing file is not overwritten")
}

func TestCopyTreeSourceErrors(t *testing.T) {
	files := fstest.MapFS{
		"a.go": {Data: []byte("package a\n")},
		"b.go": {Data: []byte("package b\n")},
	}
	tests := []struct {
		name string
		src  faultFS
	}{
		{name: "read fails", src: faultFS{files: files, openErr: "b.go"}},
		{name: "file info fails", src: faultFS{files: files, infoErr: "b.go"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dst := t.TempDir()
			written, err := copyTree(dst, tt.src, func(name string) string { return name }, strings.NewReplacer())
			require.ErrorIs(t, err, errFault)
			assert.Equal(t, []string{"a.go"}, written, "files before the failure are reported")
			assert.Equal(t, []string{"a.go"}, listFiles(t, dst), "the failing file is not written")
		})
	}
}

func TestWriteFileParentIsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, []byte("mine"), 0o644))

	require.Error(t, writeFile(filepath.Join(file, "sub", "a.go"), []byte("package a\n"), 0o644))
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data), "the file is not touched")
}

func TestRender(t *testing.T) {
	data := map[string]any{"Name": "drugox"}
	tests := []struct {
		name    string
		text    string
		want    string
		wantErr string
	}{
		{name: "ok", text: "Hi, {{.Name}}!", want: "Hi, drugox!"},
		{name: "invalid template", text: "Hi, {{.Name", wantErr: "parse template notes:"},
		{name: "missing key", text: "Hi, {{.Dir}}!", wantErr: "render template notes:"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := render(&buf, "notes", tt.text, data)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, buf.String())
		})
	}
}

func TestCheckEmptyDir(t *testing.T) {
	notEmpty := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(notEmpty, "README.md"), nil, 0o644))
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0o644))

	tests := []struct {
		name       string
		dir        string
		wantExists bool
		wantErr    bool
		target     error
	}{
		{name: "missing", dir: filepath.Join(t.TempDir(), "missing")},
		{name: "empty", dir: t.TempDir(), wantExists: true},
		{name: "not empty", dir: notEmpty, wantExists: true, wantErr: true, target: errNotEmpty},
		{name: "regular file", dir: file, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			exists, err := checkEmptyDir(t.Context(), tt.dir)
			assert.Equal(t, tt.wantExists, exists)
			if !tt.wantErr {
				require.NoError(t, err)
				return
			}
			require.Error(t, err)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			} else {
				assert.NotErrorIs(t, err, errNotEmpty)
			}
		})
	}
}
