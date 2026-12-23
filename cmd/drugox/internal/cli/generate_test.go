package cli

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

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

func TestFileMaker(t *testing.T) {
	src := fstest.MapFS{
		"cmd/app/main.go":            {Data: []byte("package main\n\nimport \"github.com/qq1060656096/drugox/templates/profiles/empty/internal/x\"\n\nvar _ = x.Name // drugox-project\n")},
		"sqlite.go":                  {Data: []byte("//go:build !drugox_mysql\n\n// Package b 用 SQLite。\npackage b\n")},
		"mysql.go":                   {Data: []byte("//go:build drugox_mysql\n\npackage b\n")},
		"queue.go":                   {Data: []byte("//drugox:file queue\n\npackage b\n")},
		"rows.go":                    {Data: []byte("package b\n\n//drugox:if http\n\nconst T = 1\n\n//drugox:else\n\n// const T = 0\n\n//drugox:end\n")},
		"marker.go":                  {Data: []byte("package b\n\n//drugox:if unknown\n//drugox:end\n")},
		"other.go":                   {Data: []byte("//go:build linux\n\npackage b\n")},
		"broken.go":                  {Data: []byte("package b\nfunc {\n")},
		"README.md.tmpl":             {Data: []byte("# {{.Name}}\n")},
		"translations/zh.toml.tmpl":  {Data: []byte("{{if .Compose}}x = 1{{end}}\n")},
		"bad.tmpl":                   {Data: []byte("{{.Missing}}")},
		"config/drugox_project.yaml": {Data: []byte("name: drugox-project\n")},
		"logo.png":                   {Data: []byte("drugox-project")},
	}
	m := fileMaker{
		src:      src,
		r:        strings.NewReplacer("github.com/qq1060656096/drugox/templates/profiles/empty", "example.com/demo", "drugox-project", "demo", "drugox_project", "demo_lib"),
		tags:     map[string]bool{"drugox_mysql": false},
		features: newFeatureSet(),
		data:     map[string]any{"Name": "demo", "Compose": false},
	}
	tests := []struct {
		name       string
		wantTarget string
		want       string
		wantSkip   bool
		wantErr    string
	}{
		{name: "cmd/app/main.go", wantTarget: "cmd/app/main.go", want: "package main\n\nimport \"example.com/demo/internal/x\"\n\nvar _ = x.Name // demo\n"},
		{name: "sqlite.go", wantTarget: "sqlite.go", want: "// Package b 用 SQLite。\npackage b\n"},
		{name: "mysql.go", wantSkip: true},
		{name: "queue.go", wantSkip: true},
		{name: "rows.go", wantTarget: "rows.go", want: "package b\n\nconst T = 0\n"},
		{name: "marker.go", wantErr: "marker.go:3: unknown feature unknown"},
		{name: "other.go", wantTarget: "other.go", want: "//go:build linux\n\npackage b\n"},
		{name: "broken.go", wantErr: "format broken.go"},
		{name: "README.md.tmpl", wantTarget: "README.md", want: "# demo\n"},
		{name: "translations/zh.toml.tmpl", wantSkip: true},
		{name: "bad.tmpl", wantErr: "render template bad.tmpl"},
		{name: "config/drugox_project.yaml", wantTarget: "config/demo_lib.yaml", want: "name: demo\n"},
		{name: "logo.png", wantTarget: "logo.png", want: "drugox-project"},
		{name: "missing.go", wantErr: "file does not exist"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			target, data, skip, err := m.make(tt.name)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantSkip, skip)
			if !tt.wantSkip {
				assert.Equal(t, tt.wantTarget, target)
				assert.Equal(t, tt.want, string(data))
			}
		})
	}
}

func TestApplyBuildConstraint(t *testing.T) {
	tags := map[string]bool{"drugox_mysql": true, "drugox_redis": false}
	tests := []struct {
		name     string
		src      string
		want     string
		wantKeep bool
		wantErr  bool
	}{
		{name: "no constraint", src: "package a\n", want: "package a\n", wantKeep: true},
		{name: "true", src: "//go:build drugox_mysql\n\npackage a\n", want: "package a\n", wantKeep: true},
		{name: "true with and", src: "//go:build drugox_mysql && !drugox_redis\n\npackage a\n", want: "package a\n", wantKeep: true},
		{name: "false", src: "//go:build drugox_redis\n\npackage a\n"},
		{name: "after a comment", src: "// 版权说明\n\n//go:build drugox_mysql\n\npackage a\n", want: "// 版权说明\n\npackage a\n", wantKeep: true},
		{name: "other tags are kept", src: "//go:build drugox_mysql && linux\n\npackage a\n", want: "//go:build drugox_mysql && linux\n\npackage a\n", wantKeep: true},
		{name: "after package is not a constraint", src: "package a\n\n//go:build drugox_redis\n", want: "package a\n\n//go:build drugox_redis\n", wantKeep: true},
		{name: "invalid", src: "//go:build drugox_mysql &&\n\npackage a\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, keep, err := applyBuildConstraint([]byte(tt.src), tags)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantKeep, keep)
			if tt.wantKeep {
				assert.Equal(t, tt.want, string(got))
			}
		})
	}
}

func TestModuleMigrations(t *testing.T) {
	src := fstest.MapFS{
		"migrations/business/000001_20261215_create_books.book.sqlite.sql":    {},
		"migrations/business/000001_20261215_create_books.book.mysql.sql":     {},
		"migrations/business/000002_20261215_add_index.book._.sql":            {},
		"migrations/business/000003_20261215_seed.book._.sql":                 {},
		"migrations/business/000003_20261215_seed.book.mysql.sql":             {},
		"migrations/business/000004_20261215_create_loans.lending.sqlite.sql": {},
		"migrations/business/README.md":                                       {},
	}
	names := func(list []templateMigration) []string {
		var out []string
		for _, m := range list {
			out = append(out, m.name+"."+m.driver)
		}
		return out
	}
	got, err := moduleMigrations(src, "business", "book", "sqlite")
	require.NoError(t, err)
	assert.Equal(t, []string{"create_books.sqlite", "add_index._", "seed._"}, names(got))
	assert.Equal(t, "migrations/business/000001_20261215_create_books.book.sqlite.sql", got[0].file)

	got, err = moduleMigrations(src, "business", "book", "mysql")
	require.NoError(t, err)
	assert.Equal(t, []string{"create_books.mysql", "add_index._", "seed.mysql"}, names(got), "the driver's own file wins")

	got, err = moduleMigrations(src, "business", "lending", "mysql")
	require.NoError(t, err)
	assert.Empty(t, got)
	got, err = moduleMigrations(src, "queue", "mqueue", "sqlite")
	require.NoError(t, err)
	assert.Empty(t, got, "a missing group has no migrations")

	_, err = moduleMigrations(faultFS{files: src, readDirErr: "migrations/business"}, "business", "book", "sqlite")
	require.ErrorIs(t, err, errFault)
}

func TestMigrationName(t *testing.T) {
	now := time.Date(2026, 12, 15, 23, 30, 0, 0, time.FixedZone("UTC-8", -8*3600))
	assert.Equal(t, "000012_20261216_create_products.product.sqlite.sql", migrationName(12, now, "create_products", "product", "sqlite"), "the date is in UTC")
}

func TestLastMigration(t *testing.T) {
	dir := t.TempDir()
	got, err := lastMigration(filepath.Join(dir, "missing"))
	require.NoError(t, err)
	assert.Zero(t, got)
	for _, name := range []string{"000002_20261215_a.book._.sql", "000010_20261215_b.book.sqlite.sql", "notes.md", "000099_bad.sql"} {
		require.NoError(t, os.WriteFile(filepath.Join(dir, name), nil, 0o644))
	}
	got, err = lastMigration(dir)
	require.NoError(t, err)
	assert.Equal(t, 10, got)
	_, err = lastMigration(filepath.Join(dir, "notes.md"))
	require.Error(t, err)
}

func TestFilePerm(t *testing.T) {
	assert.Equal(t, fs.FileMode(0o644), filePerm(0o444))
	assert.Equal(t, fs.FileMode(0o755), filePerm(0o555))
}

func TestWriteFileKeepsExisting(t *testing.T) {
	name := filepath.Join(t.TempDir(), "sub", "a.txt")
	require.NoError(t, writeFile(name, []byte("first"), 0o644))
	require.ErrorIs(t, writeFile(name, []byte("second"), 0o644), fs.ErrExist)
	data, err := os.ReadFile(name)
	require.NoError(t, err)
	assert.Equal(t, "first", string(data))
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
