package profiles

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue/database"
)

// errFault 是 faultFS 注入的错误。
var errFault = errors.New("injected fault")

// faultFS 包装 files，在指定的路径上返回 errFault：打开 openErr、取子目录 subErr 时出错，其他操作照常交给 files。
// 路径都是 / 分隔的相对路径，为空表示不注入。只实现 fs.FS 和 fs.SubFS，fs.ReadDir、fs.ReadFile 等都要经过 Open。
type faultFS struct {
	files   fstest.MapFS
	openErr string
	subErr  string
}

func (f faultFS) Open(name string) (fs.File, error) {
	if name == f.openErr {
		return nil, &fs.PathError{Op: "open", Path: name, Err: errFault}
	}
	return f.files.Open(name)
}

func (f faultFS) Sub(dir string) (fs.FS, error) {
	if dir == f.subErr {
		return nil, &fs.PathError{Op: "sub", Path: dir, Err: errFault}
	}
	// 包一层只留下 Open，否则 fs.Sub 又会调用回这个方法
	return fs.Sub(struct{ fs.FS }{f}, dir)
}

// demoInfo 是 demoFS 里 profile demo 的 profile.yaml。
const demoInfo = "name: demo\ndescription: Demo\nmodule_template: internal/module/hello\nnotes: cd {{.Dir}}\n"

// demoFS 返回一个文件系统：demo 是 profile，docs 是没有 profile.yaml 的目录，embed.go 是根目录下的文件。
func demoFS() fstest.MapFS {
	return fstest.MapFS{
		"demo/" + InfoFile:                    {Data: []byte(demoInfo)},
		"demo/" + GoModTemplate:               {Data: []byte("module {{.ModulePath}}\n")},
		"demo/internal/module/hello/hello.go": {Data: []byte("package hello\n")},
		"docs/README.md":                      {Data: []byte("not a profile\n")},
		"embed.go":                            {Data: []byte("package profiles\n")},
	}
}

func TestList(t *testing.T) {
	list, err := List()
	require.NoError(t, err)

	var names []string
	for _, p := range list {
		names = append(names, p.Name)
	}
	assert.Subset(t, names, []string{"hello", "lite", "queue", "standard", "plus", "saas", "rag"})
	assert.True(t, slices.IsSorted(names), "sorted by name: %v", names)

	for _, p := range list {
		t.Run(p.Name, func(t *testing.T) {
			got, files, err := Get(p.Name)
			require.NoError(t, err)
			assert.Equal(t, p, got)
			assert.NotEmpty(t, p.Description)
			assert.Contains(t, p.Notes, "{{.Dir}}")
			assert.Equal(t, "github.com/qq1060656096/drugox/profiles/"+p.Name, p.ImportPath())

			assert.FileExists(t, path.Join(p.Name, GoModTemplate))
			for _, name := range []string{GoModTemplate, InfoFile, ".env.example", "cmd/app/main.go"} {
				_, err := fs.Stat(files, name)
				assert.NoError(t, err, "%s is embedded", name)
			}
			_, err = fs.Stat(files, "go.mod")
			require.ErrorIs(t, err, fs.ErrNotExist, "profile must not have go.mod")
			source, dir := p.TemplateSource()
			info, err := fs.Stat(FS, path.Join(source, dir))
			require.NoError(t, err)
			assert.True(t, info.IsDir())
		})
	}
}

// TestEmbedded 检查磁盘上 profile 目录里的每个文件（包括 .gitignore 等以 . 开头的文件）都被嵌入，内容相同。
func TestEmbedded(t *testing.T) {
	list, err := List()
	require.NoError(t, err)
	for _, p := range list {
		t.Run(p.Name, func(t *testing.T) {
			_, files, err := Get(p.Name)
			require.NoError(t, err)
			disk := os.DirFS(p.Name)
			n := 0
			err = fs.WalkDir(disk, ".", func(name string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				want, err := fs.ReadFile(disk, name)
				require.NoError(t, err)
				got, err := fs.ReadFile(files, name)
				require.NoError(t, err, "%s is embedded", name)
				assert.Equal(t, want, got, name)
				n++
				return nil
			})
			require.NoError(t, err)
			assert.Positive(t, n)
		})
	}
}

// TestSharedFiles 检查公共文件在每个 profile 里都存在，把 SharedFileVariants 里的改动换回原文后，
// 和第一个 profile 的逐字节相同（只有一个 profile 时只检查存在）。
func TestSharedFiles(t *testing.T) {
	list, err := List()
	require.NoError(t, err)
	require.NotEmpty(t, list)

	for _, name := range SharedFiles {
		t.Run(name, func(t *testing.T) {
			read := func(profile string) []byte {
				b, err := fs.ReadFile(FS, path.Join(profile, name))
				require.NoError(t, err)
				for _, v := range SharedFileVariants[profile][name] {
					require.Equal(t, 1, bytes.Count(b, []byte(v.Variant)), "%s of %s contains %q exactly once", name, profile, v.Variant)
					b = bytes.Replace(b, []byte(v.Variant), []byte(v.Shared), 1)
				}
				return b
			}
			want := read(list[0].Name)
			for _, p := range list[1:] {
				assert.True(t, bytes.Equal(want, read(p.Name)), "%s differs between %s and %s", name, list[0].Name, p.Name)
			}
		})
	}
}

// TestSharedFileVariants 检查 SharedFileVariants 里只有存在的 profile 和 SharedFiles 里的文件。
func TestSharedFileVariants(t *testing.T) {
	for profile, files := range SharedFileVariants {
		_, _, err := Get(profile)
		require.NoError(t, err, profile)
		for name, variants := range files {
			assert.Contains(t, SharedFiles, name, "%s of %s", name, profile)
			assert.NotEmpty(t, variants, "%s of %s", name, profile)
		}
	}
}

// TestQueueSchema 检查各 profile 建队列表的迁移和 mqueue/database 对应驱动的 Schema 相同：drugox 改了表结构时同步改模板。
func TestQueueSchema(t *testing.T) {
	tests := []struct {
		profile, driver, file string
	}{
		{profile: "queue", driver: "sqlite", file: "queue/migrations/queue/000001_20261212_create_mqueue_tables.mqueue.sqlite.sql"},
		{profile: "plus", driver: "mysql", file: "plus/migrations/default/000002_20261212_create_mqueue_tables.mqueue.mysql.sql"},
		{profile: "saas", driver: "mysql", file: "saas/migrations/default/000001_20261212_create_mqueue_tables.mqueue.mysql.sql"},
	}
	for _, tt := range tests {
		t.Run(tt.profile, func(t *testing.T) {
			want, err := database.Schema(tt.driver)
			require.NoError(t, err)
			got, err := fs.ReadFile(FS, tt.file)
			require.NoError(t, err)
			assert.Equal(t, want, string(got))
		})
	}
}

func TestGetNotFound(t *testing.T) {
	for _, name := range []string{"", ".", "..", "nope", "hello/cmd", "../profiles", "embed.go"} {
		t.Run(name, func(t *testing.T) {
			_, _, err := Get(name)
			require.ErrorIs(t, err, ErrNotFound)
		})
	}
}

func TestListFS(t *testing.T) {
	got, err := list(demoFS())
	require.NoError(t, err)
	want := Profile{Name: "demo", Description: "Demo", ModuleTemplate: "internal/module/hello", Notes: "cd {{.Dir}}"}
	assert.Equal(t, []Profile{want}, got, "docs without profile.yaml and the file embed.go are skipped")

	p, files, err := get(demoFS(), "demo")
	require.NoError(t, err)
	assert.Equal(t, want, p)
	source, dir := p.TemplateSource()
	assert.Equal(t, "demo", source)
	assert.Equal(t, "internal/module/hello", dir)
	data, err := fs.ReadFile(files, GoModTemplate)
	require.NoError(t, err, "the files are rooted at the profile directory")
	assert.Equal(t, "module {{.ModulePath}}\n", string(data))

	_, _, err = get(demoFS(), "docs")
	require.ErrorIs(t, err, ErrNotFound, "a directory without profile.yaml is not a profile")
}

// TestExternalTemplate 检查两个 profile 可以互用对方的实际目录，不递归解析样板，也不混合项目文件。
func TestExternalTemplate(t *testing.T) {
	fsys := demoFS()
	fsys["demo/"+InfoFile] = &fstest.MapFile{Data: []byte("name: demo\nmodule_template: shop:internal/module/book\n")}
	fsys["shop/"+InfoFile] = &fstest.MapFile{Data: []byte("name: shop\nmodule_template: demo:internal/module/hello\n")}
	fsys["shop/internal/module/book/module.go"] = &fstest.MapFile{Data: []byte("package book\n")}

	all, err := list(fsys)
	require.NoError(t, err)
	require.Len(t, all, 2)
	p, files, err := get(fsys, "shop")
	require.NoError(t, err)
	assert.Equal(t, "shop", p.Name)
	assert.Equal(t, "demo:internal/module/hello", p.ModuleTemplate)
	source, dir := p.TemplateSource()
	assert.Equal(t, "demo", source)
	assert.Equal(t, "internal/module/hello", dir)
	_, err = fs.Stat(files, "internal/module/book/module.go")
	require.NoError(t, err)
	_, err = fs.Stat(files, dir)
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestListReadDirFails(t *testing.T) {
	got, err := list(faultFS{files: demoFS(), openErr: "."})
	require.ErrorIs(t, err, errFault)
	require.EqualError(t, err, "profiles: open .: injected fault")
	assert.Nil(t, got)
}

// TestInvalidProfile 检查坏掉的 profile 报告为错误：Get 不当它不存在，List 不跳过它。
func TestInvalidProfile(t *testing.T) {
	invalidInfo := demoFS()
	invalidInfo["demo/"+InfoFile] = &fstest.MapFile{Data: []byte("name: [demo\n")}
	wrongName := demoFS()
	wrongName["demo/"+InfoFile] = &fstest.MapFile{Data: []byte("name: other\nmodule_template: internal/module/hello\n")}
	noTemplate := demoFS()
	delete(noTemplate, "demo/internal/module/hello/hello.go")
	notProfile := demoFS()
	notProfile["demo/"+InfoFile] = &fstest.MapFile{Data: []byte("name: demo\nmodule_template: docs:examples\n")}
	notProfile["docs/examples/example.go"] = &fstest.MapFile{}
	badSource := demoFS()
	badSource["demo/"+InfoFile] = notProfile["demo/"+InfoFile]
	badSource["docs/"+InfoFile] = &fstest.MapFile{Data: []byte(demoInfo)}

	tests := []struct {
		name    string
		fsys    fs.FS
		wantErr string
		fault   bool // 错误是 faultFS 注入的
	}{
		{name: "sub fails", fsys: faultFS{files: demoFS(), subErr: "demo"}, wantErr: "profiles: sub demo: injected fault", fault: true},
		{name: "profile.yaml unreadable", fsys: faultFS{files: demoFS(), openErr: "demo/" + InfoFile}, wantErr: "profiles: open profile.yaml: injected fault", fault: true},
		{name: "profile.yaml invalid", fsys: invalidInfo, wantErr: "profiles: parse demo/profile.yaml: "},
		{name: "name mismatch", fsys: wrongName, wantErr: `name "other" does not match directory "demo"`},
		{name: "module template missing", fsys: noTemplate, wantErr: `profiles: demo/profile.yaml: module_template "internal/module/hello" is not a directory`},
		{name: "source is not a profile", fsys: notProfile, wantErr: `module_template "docs:examples" refers to unknown profile "docs"`},
		{name: "source name mismatch", fsys: badSource, wantErr: `name "demo" does not match directory "docs"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, files, err := get(tt.fsys, "demo")
			require.ErrorContains(t, err, tt.wantErr)
			assert.Equal(t, tt.fault, errors.Is(err, errFault), "the injected fault is wrapped: %v", err)
			assert.NotErrorIs(t, err, ErrNotFound, "an invalid profile is not reported as missing")
			assert.Equal(t, Profile{}, p)
			assert.Nil(t, files)

			got, listErr := list(tt.fsys)
			require.EqualError(t, listErr, err.Error(), "list reports the invalid profile instead of skipping it")
			assert.Nil(t, got)
		})
	}
}

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		data    string
		want    Profile
		wantErr bool
	}{
		{
			name: "all fields",
			data: "name: demo\ndescription: Example   # comment\nmodule_template: internal/module/demo\nnotes: |\n  cd {{.Dir}}\n  make run\n",
			want: Profile{Name: "demo", Description: "Example", ModuleTemplate: "internal/module/demo", Notes: "cd {{.Dir}}\nmake run\n"},
		},
		{name: "unknown field", data: "name: demo\nmodule_templates: x\n", wantErr: true},
		{name: "invalid yaml", data: "name: [demo\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parse([]byte(tt.data))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestValidateTemplate 检查本地和跨 profile 的样板引用都只能指向来源内的实际目录。
func TestValidateTemplate(t *testing.T) {
	files, err := fs.Sub(FS, "hello")
	require.NoError(t, err)
	tests := []struct {
		name, template, wantErr string
	}{
		{name: "local", template: "internal/module/hello"},
		{name: "external", template: "lite:internal/module/article"},
		{name: "empty template", wantErr: "invalid module_template"},
		{name: "dot template", template: ".", wantErr: "invalid module_template"},
		{name: "missing template", template: "internal/module/nope", wantErr: "is not a directory"},
		{name: "file template", template: "go.mod.tmpl", wantErr: "is not a directory"},
		{name: "empty source", template: ":internal/module/hello", wantErr: "invalid module_template"},
		{name: "dot source", template: ".:lite/internal/module/article", wantErr: "invalid module_template"},
		{name: "nested source", template: "lite/internal:module/article", wantErr: "invalid module_template"},
		{name: "parent source", template: "..:internal/module/hello", wantErr: "invalid module_template"},
		{name: "unknown source", template: "missing:internal/module/hello", wantErr: "unknown profile"},
		{name: "extra colon", template: "lite:hello:internal/module/hello", wantErr: "invalid module_template"},
		{name: "empty path", template: "lite:", wantErr: "invalid module_template"},
		{name: "dot path", template: "lite:.", wantErr: "invalid module_template"},
		{name: "absolute path", template: "lite:/internal/module/article", wantErr: "invalid module_template"},
		{name: "parent path", template: "lite:../hello/internal/module/hello", wantErr: "invalid module_template"},
		{name: "backslash", template: `lite:..\hello\internal\module\hello`, wantErr: "invalid module_template"},
		{name: "missing in source", template: "lite:internal/module/hello", wantErr: "is not a directory"},
		{name: "file in source", template: "lite:profile.yaml", wantErr: "is not a directory"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := Profile{Name: "hello", ModuleTemplate: tt.template}
			err := p.validateTemplate(FS, files)
			if tt.wantErr == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}
