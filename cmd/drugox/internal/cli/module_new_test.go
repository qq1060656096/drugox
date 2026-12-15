package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// moduleNew 用 drugox 版本 version 在项目根目录 dir 里执行 module new，返回输出。
func moduleNew(t *testing.T, dir string, opts moduleNewOptions, version string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runModuleNew(t.Context(), &out, dir, opts, version, time.Now())
	return out.String(), err
}

// writeText 把 content 写进项目 dir 里的文件 name（/ 分隔），上级目录不存在时创建。
func writeText(t *testing.T, dir, name, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(name))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(content), 0o644))
}

// productFiles 是样板 product 生成的文件，相对模块目录。
var productFiles = []string{
	"module.go",
	"biz/product.go", "biz/product_test.go", "biz/biztest/repo.go", "biz/biztest/repo_test.go",
	"data/product.go", "data/product_test.go",
	"service/product.go", "service/product_test.go", "service/imports_test.go",
	"entry/doc.go", "entry/http.go", "entry/http_test.go", "entry/cmd.go", "entry/cmd_test.go",
	"translations/zh-CN.toml",
}

func TestModuleNew(t *testing.T) {
	dir := newProject(t)
	out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.NoError(t, err)

	module := filepath.Join(dir, "internal/module/product")
	assert.ElementsMatch(t, productFiles, listFiles(t, module))
	for _, f := range listFiles(t, module) {
		text := readText(t, module, f)
		assert.NotContains(t, text, "drugox/templates", f)
		assert.NotContains(t, text, "//go:build drugox_", f)
	}
	assert.Contains(t, readText(t, module, "module.go"), `"example.com/demo/internal/infra/bizdb"`)
	assert.Equal(t, []string{"000001_" + today() + "_create_products.product.sqlite.sql"}, migrationFiles(t, dir, "business"))
	main := readText(t, dir, "cmd/app/main.go")
	assert.Contains(t, main, "\t\"example.com/demo/internal/module/product\"\n")
	assert.Contains(t, main, "\t\t\tproduct.Module(),\n")

	assert.Contains(t, out, "Generated module product in internal/module/product (16 files)\n")
	assert.Contains(t, out, "Created migration files:\n  migrations/business/000001_"+today()+"_create_products.product.sqlite.sql\n")
	assert.Contains(t, out, "Registered the module in cmd/app/main.go:\n  + import \"example.com/demo/internal/module/product\"\n  + product.Module(),\n")
	assert.Contains(t, out, "  go run ./cmd/app product create --name test\n")
	assert.Contains(t, out, "  curl localhost:8080/products ")
	assert.NoDirExists(t, filepath.Join(dir, ".drugox/pending/module-product.json"))
	entries, err := os.ReadDir(filepath.Join(dir, ".drugox/tmp"))
	require.NoError(t, err)
	assert.Empty(t, entries, "the stage directory is removed")

	// 改过的 product 不受下一个模块影响
	writeText(t, module, "biz/product.go", readText(t, module, "biz/product.go")+"\n// 手写的代码\n")
	before := map[string]string{}
	for _, f := range listFiles(t, module) {
		before[f] = readText(t, module, f)
	}
	migration := readText(t, dir, "migrations/business/000001_"+today()+"_create_products.product.sqlite.sql")

	_, err = moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.1.0")
	require.NoError(t, err)
	for f, text := range before {
		assert.Equal(t, text, readText(t, module, f), "%s is kept", f)
	}
	assert.Equal(t, migration, readText(t, dir, "migrations/business/000001_"+today()+"_create_products.product.sqlite.sql"))
	assert.Equal(t, []string{
		"000001_" + today() + "_create_products.product.sqlite.sql",
		"000002_" + today() + "_create_order_items.order_item.sqlite.sql",
	}, migrationFiles(t, dir, "business"))
	orderItem := filepath.Join(dir, "internal/module/order_item")
	for _, f := range listFiles(t, orderItem) {
		text := readText(t, orderItem, f)
		for _, s := range []string{"product", "Product", "PRODUCT"} {
			assert.NotContains(t, text, s, f)
		}
	}
	assert.Contains(t, readText(t, orderItem, "entry/http.go"), `"/order_items/{id}"`)
	assert.Contains(t, readText(t, orderItem, "biz/order_item.go"), "type OrderItem struct")
	assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\tproduct.Module(),\n\t\t\torder_item.Module(),\n")
}

func TestModuleNewVariants(t *testing.T) {
	t.Run("mysql tenant", func(t *testing.T) {
		dir := newProject(t, "--db", "mysql", "--tenant")
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, []string{"000001_" + today() + "_create_products.product.mysql.sql"}, migrationFiles(t, dir, "business"))
		assert.Contains(t, out, "go run ./cmd/app product create --tenant a --name test")
		assert.Contains(t, out, "curl -H 'x-tenant-id: a' localhost:8080/products")
	})
	t.Run("after an example", func(t *testing.T) {
		dir := newProject(t, "--example", "standard")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		files := migrationFiles(t, dir, "business")
		require.Len(t, files, 3)
		assert.Equal(t, "000003_"+today()+"_create_products.product.sqlite.sql", files[2])
		assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\tlending.Module(),\n\t\t\tproduct.Module(),\n")
	})
	t.Run("plural", func(t *testing.T) {
		dir := newProject(t)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "person", Plural: "people"}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, []string{"000001_" + today() + "_create_people.person.sqlite.sql"}, migrationFiles(t, dir, "business"))
		assert.Contains(t, readText(t, dir, "internal/module/person/entry/http.go"), `"/people/{id}"`)
		assert.Contains(t, out, "curl localhost:8080/people ")
		assert.Contains(t, out, "the routes use the plural: /people")
	})
	t.Run("no register", func(t *testing.T) {
		dir := newProject(t)
		main := readText(t, dir, "cmd/app/main.go")
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "product", NoRegister: true}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, main, readText(t, dir, "cmd/app/main.go"))
		assert.Contains(t, out, `Not registered (--no-register); to register it, add to cmd/app/main.go: import "example.com/demo/internal/module/product"; product.Module()`)
	})
	t.Run("cannot register", func(t *testing.T) {
		dir := newProject(t)
		main := readText(t, dir, "cmd/app/main.go")
		require.Contains(t, main, "Modules:    []app.Module{},")
		main = strings.Replace(main, "Modules:    []app.Module{},", "Modules:    append([]app.Module{}),", 1)
		writeText(t, dir, "cmd/app/main.go", main)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		assert.Contains(t, out, "Could not register the module in cmd/app/main.go (cannot register the module automatically: ")
		assert.Contains(t, out, `add it manually: import "example.com/demo/internal/module/product"; product.Module()`)
		assert.DirExists(t, filepath.Join(dir, "internal/module/product"), "the module is still generated")
		assert.Equal(t, main, readText(t, dir, "cmd/app/main.go"))
	})
	t.Run("version", func(t *testing.T) {
		dir := newProject(t)
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.2.0")
		require.ErrorIs(t, err, errVersionMismatch)
		assert.ErrorContains(t, err, "this project depends on drugox v0.1.0, but this command is drugox v0.2.0; run go tool drugox module new product")
		_, err = moduleNew(t, dir, moduleNewOptions{Name: "product"}, "(devel)")
		require.NoError(t, err, "a development build is not checked")
		writeText(t, dir, "go.mod", readText(t, dir, "go.mod")+"\nreplace github.com/qq1060656096/drugox => ../drugox\n")
		_, err = moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.2.0")
		require.NoError(t, err, "a replaced drugox is not checked")
	})
}

func TestModuleNewErrors(t *testing.T) {
	const okConfig = "database:\n  business:\n    default:\n      driver: sqlite\ncache:\n  bins:\n    default:\n      driver: \"null\"\n"
	tests := []struct {
		name    string
		opts    moduleNewOptions
		setup   func(t *testing.T, dir string)
		wantErr string
		target  error
	}{
		{name: "invalid name", opts: moduleNewOptions{Name: "Order"}, wantErr: `invalid name "Order"`},
		{name: "reserved name", opts: moduleNewOptions{Name: "queue"}, wantErr: "used by the app"},
		{name: "invalid plural", opts: moduleNewOptions{Name: "person", Plural: "People"}, wantErr: `invalid --plural "People"`},
		{name: "no go.mod", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, "go.mod"))) }, wantErr: "go.mod not found in the current directory"},
		{name: "no module path", setup: func(t *testing.T, dir string) { writeText(t, dir, "go.mod", "go 1.27\n") }, wantErr: "module path not found in go.mod"},
		{name: "no project file", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, projectFile))) }, target: errNoProjectFile},
		{name: "no bizdb", setup: func(t *testing.T, dir string) {
			require.NoError(t, os.RemoveAll(filepath.Join(dir, "internal/infra/bizdb")))
		},
			target: errMissingConfig, wantErr: "internal/infra/bizdb not found"},
		{name: "no config", setup: func(t *testing.T, dir string) {
			require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
		},
			target: errMissingConfig, wantErr: "config/config.yaml not found"},
		{name: "invalid config", setup: func(t *testing.T, dir string) { writeText(t, dir, "config/config.yaml", "database: [\n") }, wantErr: "config/config.yaml: "},
		{name: "no business connections", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "config/config.yaml", "database:\n  queue:\n    default:\n      driver: sqlite\ncache:\n  bins:\n    default: {}\n")
		}, target: errMissingConfig, wantErr: "no connections in database.business"},
		{name: "driver mismatch", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "config/config.yaml", strings.Replace(okConfig, "driver: sqlite", "driver: mysql", 1))
		}, target: errMissingConfig, wantErr: "database.business.default uses driver mysql, but .drugox.yaml says db: sqlite"},
		{name: "no default cache bin", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "config/config.yaml", "database:\n  business:\n    default:\n      driver: sqlite\ncache:\n  bins:\n    other: {}\n")
		}, target: errMissingConfig, wantErr: "has no cache.bins.default"},
		{name: "no tenant section", setup: func(t *testing.T, dir string) {
			writeText(t, dir, projectFile, "db: sqlite\ntenant: true\n")
			writeText(t, dir, "config/config.yaml", okConfig)
		}, target: errMissingConfig, wantErr: "has no tenant section"},
		{name: "module directory exists", setup: func(t *testing.T, dir string) { writeText(t, dir, "internal/module/product/notes.md", "mine") },
			target: errModuleExists, wantErr: "module directory already exists: internal/module/product"},
		{name: "migration exists", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "migrations/business/000001_20261201_create_products.product._.sql", "")
		}, target: errModuleExists, wantErr: "migrations of module product already exist: migrations/business/000001_20261201_create_products.product._.sql"},
		{name: "already imported", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "cmd/app/main.go", readText(t, dir, "cmd/app/main.go")+"\n// \"example.com/demo/internal/module/product\"\n")
		}, target: errModuleExists, wantErr: "cmd/app/main.go already imports module product"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newProject(t)
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			opts := tt.opts
			if opts.Name == "" {
				opts.Name = "product"
			}
			_, err := moduleNew(t, dir, opts, "v0.1.0")
			require.Error(t, err)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			}
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			}
			assert.NoFileExists(t, filepath.Join(dir, "internal/module", opts.Name, "module.go"), "nothing is generated")
			assert.NoDirExists(t, filepath.Join(dir, pendingDir))
		})
	}
	t.Run("config with variables", func(t *testing.T) {
		dir := newProject(t)
		writeText(t, dir, "config/config.yaml", strings.Replace(okConfig, "driver: sqlite", "driver: ${DB_DRIVER}", 1))
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err, "a driver from a variable is not checked")
	})
}

func TestModuleNewRecoversInterruptedRun(t *testing.T) {
	dir := newProject(t)
	main := readText(t, dir, "cmd/app/main.go")
	migration := "migrations/business/000001_20261201_create_products.product.sqlite.sql"
	// 上次中断时留下的：模块目录、迁移、暂存目录、改了一半的 main.go 和记录
	writeText(t, dir, "internal/module/product/module.go", "package product\n")
	writeText(t, dir, migration, "CREATE TABLE products (id INTEGER);\n")
	writeText(t, dir, ".drugox/tmp/module-product-1/module/x.go", "package x\n")
	writeText(t, dir, "cmd/app/main.go", main+"// registered\n")
	journal, err := json.Marshal(pending{
		Module: "product", Dir: "internal/module/product", Migrations: []string{migration},
		Stage: ".drugox/tmp/module-product-1", MainBefore: main, MainAfter: main + "// registered\n",
	})
	require.NoError(t, err)
	writeText(t, dir, ".drugox/pending/module-product.json", string(journal))
	// 记录里不在 module new 目录下的路径不删
	writeText(t, dir, "keep.sql", "mine")
	writeText(t, dir, "internal/module/other/module.go", "package other\n")
	evil, err := json.Marshal(pending{
		Module: "other", Dir: "internal/module/../../keep.sql", Migrations: []string{"../keep.sql", "migrations/../keep.sql"},
		Stage: "../keep.sql",
	})
	require.NoError(t, err)
	writeText(t, dir, ".drugox/pending/module-other.json", string(evil))

	out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.NoError(t, err)
	assert.Contains(t, out, "Rolled back the interrupted module new product: removed internal/module/product and its migrations "+migration+"\n")
	assert.Equal(t, []string{"000001_" + today() + "_create_products.product.sqlite.sql"}, migrationFiles(t, dir, "business"), "the old migration is removed and the number is reused")
	assert.ElementsMatch(t, productFiles, listFiles(t, filepath.Join(dir, "internal/module/product")))
	assert.Equal(t, 1, strings.Count(readText(t, dir, "cmd/app/main.go"), "product.Module()"))
	assert.NotContains(t, readText(t, dir, "cmd/app/main.go"), "// registered")
	assert.Equal(t, "mine", readText(t, dir, "keep.sql"))
	assert.FileExists(t, filepath.Join(dir, "internal/module/other/module.go"))
	assert.NoDirExists(t, filepath.Join(dir, ".drugox/tmp/module-product-1"))
	entries, err := os.ReadDir(filepath.Join(dir, pendingDir))
	require.NoError(t, err)
	assert.Empty(t, entries)

	writeText(t, dir, ".drugox/pending/module-bad.json", "{")
	_, err = moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.1.0")
	assert.ErrorContains(t, err, ".drugox/pending/module-bad.json: ")
	assert.NoDirExists(t, filepath.Join(dir, "internal/module/order_item"))
}

func TestModuleNewCommand(t *testing.T) {
	dir := newProject(t)
	t.Chdir(dir)
	out, err := run(t, "v0.1.0", "module", "new", "product")
	require.NoError(t, err)
	assert.Contains(t, out, "Generated module product in internal/module/product")
	_, err = run(t, "v0.1.0", "module", "new")
	require.Error(t, err)
	_, err = run(t, "v0.1.0", "module", "new", "a", "b")
	require.Error(t, err)
}

func TestParseGoMod(t *testing.T) {
	tests := []struct {
		name  string
		gomod string
		want  goModInfo
	}{
		{name: "simple", gomod: "module example.com/demo\n\nrequire github.com/qq1060656096/drugox v0.1.0\n",
			want: goModInfo{path: "example.com/demo", drugox: "v0.1.0"}},
		{name: "blocks and comments", gomod: "// 注释\nmodule \"example.com/demo\" // x\n\nrequire (\n\tgithub.com/spf13/cobra v1.9.0\n\tgithub.com/qq1060656096/drugox v0.2.0 // indirect\n)\n\nreplace (\n\tgithub.com/qq1060656096/drugox => ../drugox\n)\n",
			want: goModInfo{path: "example.com/demo", drugox: "v0.2.0", replaced: true}},
		{name: "replace line", gomod: "module m\nrequire github.com/qq1060656096/drugox v0.1.0\nreplace github.com/qq1060656096/drugox v0.1.0 => /src/drugox\n",
			want: goModInfo{path: "m", drugox: "v0.1.0", replaced: true}},
		{name: "other modules", gomod: "module m\nrequire github.com/qq1060656096/drugoxx v0.1.0\n", want: goModInfo{path: "m"}},
		{name: "empty", gomod: "", want: goModInfo{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, parseGoMod([]byte(tt.gomod)))
		})
	}
}
