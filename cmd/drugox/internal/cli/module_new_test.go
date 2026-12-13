package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles"
)

func TestModuleNew(t *testing.T) {
	dir := newProject(t, "hello")
	var out bytes.Buffer
	require.NoError(t, runModuleNew(t.Context(), &out, dir, moduleNewOptions{Name: "order_item", Profile: "hello", Dir: "internal/module"}, time.Now()))

	module := filepath.Join(dir, "internal/module/order_item")
	assert.ElementsMatch(t, []string{
		"handler.go", "handler_test.go", "module.go", "translations/zh-CN.toml",
	}, listFiles(t, module))

	for _, name := range listFiles(t, module) {
		data, err := os.ReadFile(filepath.Join(module, name))
		require.NoError(t, err)
		for _, s := range []string{"hello", "Hello", "drugox/profiles/", "drugox_hello", "drugox-hello"} {
			assert.NotContains(t, string(data), s, name)
		}
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(module, name))
		require.NoError(t, err)
		return string(data)
	}
	assert.Contains(t, read("module.go"), "package order_item\n")
	assert.Contains(t, read("module.go"), `"github.com/qq1060656096/drugox/app"`, "drugox imports are kept")
	assert.Contains(t, read("module.go"), `Name:         "order_item",`)
	assert.Contains(t, read("module.go"), `r.Get("/order_item", mhttpx.Handle(handleGet))`)
	assert.Contains(t, read("handler.go"), "func handleGet(")
	assert.Contains(t, read("handler.go"), `mlang.T(r.Context(), "Hi, {{.Name}}!"`, "texts are not renamed")
	assert.Contains(t, read("translations/zh-CN.toml"), "[\"Hi, {{.Name}}!\"]\nother = \"你好，{{.Name}}！\"")
	assert.NoDirExists(t, filepath.Join(dir, "migrations"), "hello has no migrations")

	assert.Contains(t, out.String(), "Generated module internal/module/order_item from template internal/module/hello of profile hello")
	assert.Contains(t, out.String(), `import "example.com/demo/internal/module/order_item"`)
	assert.Contains(t, out.String(), "order_item.Module()")
	assert.NotContains(t, out.String(), "migrate up", "no migrations to run")
}

func TestModuleNewMigrations(t *testing.T) {
	// 假 profile custom 的样板 demo 的迁移在 profile 根目录的 migrations 里，文件名里的模块是 demo
	useProfiles(t, fakeProfile{
		Profile: profiles.Profile{Name: "custom", ModuleTemplate: "internal/module/demo"},
		files: fstest.MapFS{
			"internal/module/demo/module.go":                                    {Data: []byte("package demo\n")},
			"migrations/embed.go":                                               {Data: []byte("package migrations\n")},
			"migrations/README.md":                                              {Data: []byte("not a group\n")},
			"migrations/default/000001_20240101_create_users.user._.sql":        {Data: []byte("CREATE TABLE users (id INT);\n")},
			"migrations/default/000002_20240101_create_demos.demo.mysql.sql":    {Data: []byte("CREATE TABLE demos (id INT) ENGINE=InnoDB;\n")},
			"migrations/default/000002_20240101_create_demos.demo.postgres.sql": {Data: []byte("CREATE TABLE demos (id INT);\n")},
			"migrations/default/000003_20240102_add_demos_note.demo._.sql":      {Data: []byte("ALTER TABLE demos ADD note VARCHAR(255);\n")},
			"migrations/default/notes.txt":                                      {Data: []byte("not a migration\n")},
			"migrations/business/000001_20240103_create_demo_logs.demo._.sql":   {Data: []byte("CREATE TABLE demo_logs (id INT);\n")},
		},
	})
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o644))
	// 项目的 default 分组已经有两个迁移，新模块的迁移接在后面
	existing := []string{
		"migrations/default/000001_20261201_create_users.user._.sql",
		"migrations/default/000002_20261202_create_orders.order._.sql",
	}
	for _, name := range existing {
		require.NoError(t, os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(root, name), []byte("-- existing\n"), 0o644))
	}
	now := time.Date(2026, 12, 12, 2, 30, 0, 0, time.FixedZone("CST", 8*3600)) // UTC 12 月 11 日

	var out bytes.Buffer
	require.NoError(t, runModuleNew(t.Context(), &out, root, moduleNewOptions{Name: "order_item", Profile: "custom", Dir: "internal/module"}, now))

	created := []string{
		"migrations/business/000001_20261211_create_order_item_logs.order_item._.sql",
		"migrations/default/000003_20261211_create_order_items.order_item.mysql.sql",
		"migrations/default/000003_20261211_create_order_items.order_item.postgres.sql",
		"migrations/default/000004_20261211_add_order_items_note.order_item._.sql",
	}
	want := append([]string{"go.mod", "internal/module/order_item/module.go"}, existing...)
	assert.ElementsMatch(t, append(want, created...), listFiles(t, root),
		"migrations are renamed, numbered after the project's and dated today")
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(root, name))
		require.NoError(t, err)
		return string(data)
	}
	assert.Equal(t, "CREATE TABLE order_items (id INT) ENGINE=InnoDB;\n", read(created[1]))
	assert.Equal(t, "ALTER TABLE order_items ADD note VARCHAR(255);\n", read(created[3]))
	assert.Equal(t, "-- existing\n", read(existing[1]), "existing migrations are kept")

	assert.Contains(t, out.String(), "Created migration files:\n"+
		"  migrations/business/000001_20261211_create_order_item_logs.order_item._.sql\n"+
		"  migrations/default/000003_20261211_create_order_items.order_item.mysql.sql\n")
	assert.Contains(t, out.String(), "  - add migrations/embed.go to embed the migrations", "the project has no migrations/embed.go")
	assert.Contains(t, out.String(), "  - run make migrate (or go run ./cmd/app migrate up) to apply the new module's database migrations\n")
}

func TestModuleNewMigrationsFail(t *testing.T) {
	useProfiles(t, fakeProfile{
		Profile: profiles.Profile{Name: "custom", ModuleTemplate: "internal/module/demo"},
		files: fstest.MapFS{
			"internal/module/demo/module.go":                                    {Data: []byte("package demo\n")},
			"migrations/default/000001_20240101_create_demos.demo._.sql":        {Data: []byte("CREATE TABLE demos (id INT);\n")},
			"migrations/reporting/000001_20240101_create_demo_stats.demo._.sql": {Data: []byte("CREATE TABLE demo_stats (id INT);\n")},
		},
	})
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o644))
	// reporting 分组的目录是个文件：default 的迁移建好后，建 reporting 的迁移时失败
	require.NoError(t, os.MkdirAll(filepath.Join(root, "migrations"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(root, "migrations/reporting"), nil, 0o644))

	var out bytes.Buffer
	err := runModuleNew(t.Context(), &out, root, moduleNewOptions{Name: "order_item", Profile: "custom", Dir: "internal/module"}, time.Now())
	require.Error(t, err)
	assert.Empty(t, out.String())
	assert.NoDirExists(t, filepath.Join(root, "internal/module/order_item"), "the module is removed")
	assert.Empty(t, mustGlob(t, filepath.Join(root, "migrations/default/*")), "the created migrations are removed")
}

func TestModuleNewTemplateReadError(t *testing.T) {
	files := fstest.MapFS{
		"internal/module/demo/module.go":                             {Data: []byte("package demo\n")},
		"migrations/default/000001_20240101_create_demos.demo._.sql": {Data: []byte("")},
	}
	for _, fault := range []faultFS{
		{files: files, readDirErr: "migrations"},
		{files: files, readDirErr: "migrations/default"},
		{files: files, openErr: "migrations/default/000001_20240101_create_demos.demo._.sql"},
	} {
		useProfiles(t, fakeProfile{
			Profile: profiles.Profile{Name: "custom", ModuleTemplate: "internal/module/demo"},
			files:   fault,
		})
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/shop\n"), 0o644))

		var out bytes.Buffer
		err := runModuleNew(t.Context(), &out, root, moduleNewOptions{Name: "order_item", Profile: "custom", Dir: "internal/module"}, time.Now())
		require.ErrorIs(t, err, errFault)
		assert.Empty(t, out.String())
		assert.NoDirExists(t, filepath.Join(root, "internal"), "nothing is generated")
		assert.NoDirExists(t, filepath.Join(root, "migrations"), "nothing is generated")
	}
}

func TestModuleNewCommand(t *testing.T) {
	dir := newProject(t, "hello")
	t.Chdir(dir)

	// 不传 --profile 时用 .drugox.yaml 记录的 hello
	out, err := run(t, "v0.1.0", "module", "new", "category", "--dir", "internal/biz")
	require.NoError(t, err)
	assert.Contains(t, out, "internal/biz/category/handler.go")
	assert.FileExists(t, "internal/biz/category/handler.go")

	// 目录已存在时报错，不改已有文件
	handler, err := os.ReadFile("internal/biz/category/handler.go")
	require.NoError(t, err)
	_, err = run(t, "v0.1.0", "module", "new", "category", "--dir", "internal/biz")
	require.ErrorIs(t, err, errModuleExists)
	again, err := os.ReadFile("internal/biz/category/handler.go")
	require.NoError(t, err)
	assert.Equal(t, handler, again)

	// --plural 指定不规则复数
	_, err = run(t, "v0.1.0", "module", "new", "person", "--plural", "people", "--profile", "hello")
	require.NoError(t, err)
	data, err := os.ReadFile("internal/module/person/module.go")
	require.NoError(t, err)
	assert.Contains(t, string(data), "package person\n")
	assert.Contains(t, string(data), `r.Get("/person", mhttpx.Handle(handleGet))`)
}

func TestModuleNewErrors(t *testing.T) {
	dir := newProject(t, "hello")
	noModule := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(noModule, "go.mod"), []byte("go 1.27.0\n"), 0o644))
	bare := t.TempDir() // 有 go.mod、没有 .drugox.yaml 的项目
	require.NoError(t, os.WriteFile(filepath.Join(bare, "go.mod"), []byte("module example.com/demo\n"), 0o644))
	tests := []struct {
		name    string
		root    string
		opts    moduleNewOptions
		wantErr string
	}{
		{name: "camel case", root: dir, opts: moduleNewOptions{Name: "OrderItem"}, wantErr: "invalid name"},
		{name: "hyphen", root: dir, opts: moduleNewOptions{Name: "order-item"}, wantErr: "invalid name"},
		{name: "keyword", root: dir, opts: moduleNewOptions{Name: "type"}, wantErr: "Go keyword"},
		{name: "invalid plural", root: dir, opts: moduleNewOptions{Name: "person", Plural: "People"}, wantErr: "--plural"},
		{name: "dir outside project", root: dir, opts: moduleNewOptions{Name: "x", Dir: "../x"}, wantErr: "invalid --dir"},
		{name: "absolute dir", root: dir, opts: moduleNewOptions{Name: "x", Dir: "/tmp"}, wantErr: "invalid --dir"},
		{name: "no go.mod", root: t.TempDir(), opts: moduleNewOptions{Name: "x", Dir: "internal/module"}, wantErr: "go.mod not found"},
		{name: "no module line", root: noModule, opts: moduleNewOptions{Name: "x", Dir: "internal/module"}, wantErr: "module path not found in go.mod"},
		{name: "unknown profile", root: bare, opts: moduleNewOptions{Name: "x", Dir: "internal/module", Profile: "nope"}, wantErr: "unknown profile"},
		{name: "no .drugox.yaml and no --profile", root: bare, opts: moduleNewOptions{Name: "x", Dir: "internal/module"}, wantErr: "pass --profile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := runModuleNew(t.Context(), &bytes.Buffer{}, tt.root, tt.opts, time.Now())
			require.ErrorContains(t, err, tt.wantErr)
		})
	}
}

func TestModuleNewUnusablePaths(t *testing.T) {
	t.Run("go.mod is a directory", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, "go.mod"), 0o755))
		err := runModuleNew(t.Context(), &bytes.Buffer{}, root, moduleNewOptions{Name: "x", Dir: "internal/module"}, time.Now())
		var pe *fs.PathError
		require.ErrorAs(t, err, &pe)
		assert.Equal(t, filepath.Join(root, "go.mod"), pe.Path)
		assert.NotContains(t, err.Error(), "go.mod not found", "an unreadable go.mod is not reported as missing")
	})
	t.Run("--dir is a file", func(t *testing.T) {
		dir := newProject(t, "hello")
		readme := filepath.Join(dir, "README.md")
		before, err := os.ReadFile(readme)
		require.NoError(t, err)

		err = runModuleNew(t.Context(), &bytes.Buffer{}, dir, moduleNewOptions{Name: "x", Profile: "hello", Dir: "README.md"}, time.Now())
		var pe *fs.PathError
		require.ErrorAs(t, err, &pe)
		assert.True(t, strings.HasPrefix(pe.Path, readme), "the error is about the path under README.md: %s", pe.Path)
		assert.NotErrorIs(t, err, errModuleExists)
		after, err := os.ReadFile(readme)
		require.NoError(t, err)
		assert.Equal(t, before, after, "the file is not touched")
	})
}

func TestModuleNewProfile(t *testing.T) {
	t.Run("queue uses lite without copying article or queue settings", func(t *testing.T) {
		dir := newProject(t, "queue")
		read := func(name string) string {
			t.Helper()
			data, err := os.ReadFile(filepath.Join(dir, name))
			require.NoError(t, err)
			return string(data)
		}
		main := read("cmd/app/main.go")
		assert.Contains(t, main, "book.Module()")
		assert.NotContains(t, main, "article")
		config := read("config/config.yaml")
		queue := mustGlob(t, filepath.Join(dir, "migrations/queue/*.sql"))
		require.Len(t, queue, 1)

		// 指定非默认目录，确保替换的不只是模块名，还包括样板子包的整个导入前缀。
		var out bytes.Buffer
		now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
		opts := moduleNewOptions{Name: "order_item", Dir: "internal/biz", Profile: "lite"}
		err := runModuleNew(t.Context(), &out, dir, opts, now)
		require.ErrorContains(t, err, "--profile lite does not match profile queue")
		assert.Empty(t, out.String())
		opts.Profile = "queue"
		require.NoError(t, runModuleNew(t.Context(), &out, dir, opts, now))
		assert.Contains(t, out.String(), "from template lite:internal/module/article of profile queue")
		assert.Contains(t, read(projectFile), "profile: queue")
		assert.Equal(t, main, read("cmd/app/main.go"))
		assert.Equal(t, config, read("config/config.yaml"))
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/article"))

		const module = "internal/biz/order_item/"
		assert.Contains(t, read(module+"module.go"), `"example.com/demo/internal/biz/order_item/entry"`)
		assert.Contains(t, read(module+"data/order_item_test.go"), `"example.com/demo/migrations"`)
		for _, name := range listFiles(t, filepath.Join(dir, module)) {
			data := read(module + name)
			for _, s := range []string{"drugox/profiles/", "article", "Article", "mqueue", "Consumers:"} {
				assert.NotContains(t, data, s, name)
			}
		}
		const migration = "000002_20261220_create_order_items.order_item.sqlite.sql"
		assert.Equal(t, []string{"000001_20261213_create_books.book.sqlite.sql", migration}, listFiles(t, filepath.Join(dir, "migrations/default")))
		assert.Contains(t, read("migrations/default/"+migration), "CREATE TABLE order_items (")
		assert.Equal(t, queue, mustGlob(t, filepath.Join(dir, "migrations/queue/*.sql")))
	})
	t.Run("rag generates hello without knowledge migrations", func(t *testing.T) {
		dir := newProject(t, "rag")
		var out bytes.Buffer
		before := mustGlob(t, filepath.Join(dir, "migrations/default/*.sql"))
		require.NotEmpty(t, before)
		require.NoError(t, runModuleNew(t.Context(), &out, dir, moduleNewOptions{Name: "post", Dir: "internal/module"}, time.Now()))
		assert.Contains(t, out.String(), "from template internal/module/hello of profile rag")
		assert.FileExists(t, filepath.Join(dir, "internal/module/post/handler.go"))
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/post/data"))
		assert.Equal(t, before, mustGlob(t, filepath.Join(dir, "migrations/default/*.sql")))
	})
	t.Run("recorded profile", func(t *testing.T) {
		// standard 生成的项目不传 --profile，用 .drugox.yaml 记录的 standard 的样板 article
		dir := newProject(t, "standard")
		var out bytes.Buffer
		now := time.Date(2026, 12, 20, 8, 0, 0, 0, time.UTC)
		require.NoError(t, runModuleNew(t.Context(), &out, dir, moduleNewOptions{Name: "post", Dir: "internal/module"}, now))
		assert.Contains(t, out.String(), "from template internal/module/article of profile standard")
		assert.FileExists(t, filepath.Join(dir, "internal/module/post/entry/http.go"))
		// article 的建表迁移接在项目已有的迁移（就是 article 自己的）后面
		sql, err := os.ReadFile(filepath.Join(dir, "migrations/default/000002_20261220_create_posts.post._.sql"))
		require.NoError(t, err)
		assert.Contains(t, string(sql), "CREATE TABLE posts (")
		assert.NotContains(t, out.String(), "migrations/embed.go", "the project embeds its migrations")
	})

	t.Run("mismatch", func(t *testing.T) {
		dir := newProject(t, "hello")
		var out bytes.Buffer
		err := runModuleNew(t.Context(), &out, dir, moduleNewOptions{Name: "post", Profile: "standard", Dir: "internal/module"}, time.Now())
		require.EqualError(t, err, "--profile standard does not match profile hello recorded in .drugox.yaml; "+
			"the template of another profile may not build in this project")
		assert.Empty(t, out.String())
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/post"), "nothing is generated")
	})

	t.Run("command", func(t *testing.T) {
		t.Chdir(newProject(t, "hello"))
		_, err := run(t, "v0.1.0", "module", "new", "post", "--profile", "standard")
		require.ErrorContains(t, err, "--profile standard does not match profile hello")
		assert.NoDirExists(t, filepath.Join("internal", "module", "post"))
	})
}

func TestParseModulePath(t *testing.T) {
	tests := []struct {
		name    string
		gomod   string
		want    string
		wantErr bool
	}{
		{name: "plain", gomod: "module example.com/demo\n\ngo 1.27.0\n", want: "example.com/demo"},
		{name: "comment before", gomod: "// demo\nmodule example.com/demo // the app\n", want: "example.com/demo"},
		{name: "quoted", gomod: "module \"example.com/demo\"\n", want: "example.com/demo"},
		{name: "missing", gomod: "go 1.27.0\n", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseModulePath(t.Context(), []byte(tt.gomod))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// mustGlob 返回匹配 pattern 的文件。
func mustGlob(t *testing.T, pattern string) []string {
	t.Helper()
	matches, err := filepath.Glob(pattern)
	require.NoError(t, err)
	return matches
}
