package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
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
	"biz/doc.go", "biz/product.go", "biz/product_test.go", "biz/biztest/repo.go", "biz/biztest/repo_test.go",
	"data/doc.go", "data/data.go", "data/product.go", "data/product_test.go",
	"service/doc.go", "service/product.go", "service/product_test.go", "service/imports_test.go",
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
		assert.NotContains(t, text, "drugox:", f)
	}
	// 模块直接用应用的默认库和缓存 bin default，测试用项目的 idbtest 连库
	assert.Contains(t, readText(t, module, "module.go"), "a.DB.Default()")
	assert.Contains(t, readText(t, module, "data/product.go"), "mdb.Default.DB(ctx)")
	assert.Contains(t, readText(t, module, "service/product.go"), "mdb.Default.Transaction(ctx,")
	assert.Contains(t, readText(t, module, "service/product.go"), "s.uc.UpdateProduct(txCtx,")
	assert.Contains(t, readText(t, module, "service/product_test.go"), "TestUpdateProductRollback")
	assert.Contains(t, readText(t, module, "data/product.go"), "\ntype productRepo struct {\n")
	assert.Contains(t, readText(t, module, "data/product_test.go"), `"example.com/demo/internal/infra/idbtest"`)
	for _, s := range []string{"mqueue", "mjob", "PurgeInactive", "tenant", "Tenan", "租户", `internal/infra/idb"`} {
		for _, f := range listFiles(t, module) {
			assert.NotContains(t, readText(t, module, f), s, "plain crud: %s", f)
		}
	}
	assert.Equal(t, []string{"000001_" + today() + "_create_products.product.sqlite.sql"}, migrationFiles(t, dir, "default"))
	main := readText(t, dir, "cmd/app/main.go")
	assert.Contains(t, main, "\t\"example.com/demo/internal/module/product\"\n")
	assert.Contains(t, main, "\t\t\tproduct.Module(),\n")

	assert.Contains(t, out, "Generated module product in internal/module/product (20 files)\n")
	assert.Contains(t, out, "Created migration files:\n  migrations/default/000001_"+today()+"_create_products.product.sqlite.sql\n")
	assert.Contains(t, out, "Registered the module in cmd/app/main.go:\n  + import \"example.com/demo/internal/module/product\"\n  + product.Module(),\n")
	assert.Contains(t, out, "  go run ./cmd/app product create --name test\n")
	assert.Contains(t, out, "  curl 'localhost:8080/products?page=1&size=20' ")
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
	migration := readText(t, dir, "migrations/default/000001_"+today()+"_create_products.product.sqlite.sql")

	_, err = moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.1.0")
	require.NoError(t, err)
	for f, text := range before {
		assert.Equal(t, text, readText(t, module, f), "%s is kept", f)
	}
	assert.Equal(t, migration, readText(t, dir, "migrations/default/000001_"+today()+"_create_products.product.sqlite.sql"))
	assert.Equal(t, []string{
		"000001_" + today() + "_create_products.product.sqlite.sql",
		"000002_" + today() + "_create_order_items.order_item.sqlite.sql",
	}, migrationFiles(t, dir, "default"))
	orderItem := filepath.Join(dir, "internal/module/order_item")
	for _, f := range listFiles(t, orderItem) {
		text := readText(t, orderItem, f)
		for _, s := range []string{"product", "Product", "PRODUCT"} {
			assert.NotContains(t, text, s, f)
		}
	}
	assert.Contains(t, readText(t, orderItem, "entry/http.go"), `"/order_items/{id}"`)
	assert.Contains(t, readText(t, orderItem, "biz/order_item.go"), "type OrderItem struct")
	assert.Contains(t, readText(t, orderItem, "data/order_item.go"), "\ntype orderItemRepo struct {\n", "unexported names are lowerCamel")
	assert.Contains(t, readText(t, orderItem, "service/order_item.go"), "func (s *OrderItemService) ListOrderItem(ctx context.Context, in *ListOrderItemInput) (*ListOrderItemOutput, error)")
	// 三层的类型、工厂和转换函数都跟着换成新模块的名字：service 的 Input、Output，biz 的 Params 和业务对象
	for f, names := range map[string][]string{
		"service/order_item.go": {
			"\ntype CreateOrderItemInput struct {\n",
			"\ntype OrderItemOutput struct {\n",
			"\nfunc toOrderItemOutput(p *biz.OrderItem) OrderItemOutput {",
			"func (s *OrderItemService) GetOrderItem(ctx context.Context, id uint64) (*OrderItemOutput, error)",
		},
		"biz/order_item.go": {
			"\ntype CreateOrderItemParams struct {\n",
			"\ntype OrderItemPage struct {\n",
			"\nfunc NewOrderItem(ctx context.Context, p CreateOrderItemParams) (*OrderItem, error) {\n",
			"func (uc *OrderItemUsecase) ListOrderItem(ctx context.Context, p ListOrderItemParams) (*OrderItemPage, error)",
		},
		"data/order_item_test.go": {
			"\nfunc newOrderItem(t *testing.T, p biz.CreateOrderItemParams) *biz.OrderItem {\n",
		},
	} {
		text := readText(t, orderItem, f)
		for _, name := range names {
			assert.Contains(t, text, name, f)
		}
	}
	assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\tproduct.Module(),\n\t\t\torder_item.Module(),\n")
}

func TestModuleNewVariants(t *testing.T) {
	t.Run("mysql", func(t *testing.T) {
		dir := newProject(t, "--db", "mysql")
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		name := "000001_" + today() + "_create_products.product.mysql.sql"
		assert.Equal(t, []string{name}, migrationFiles(t, dir, "default"))
		migration := readText(t, dir, "migrations/default/"+name)
		assert.Contains(t, migration, "KEY idx_products_status (status)")
		assert.NotContains(t, migration, "tenant")
		assert.Contains(t, out, "go run ./cmd/app product create --name test")
		assert.Contains(t, out, "curl 'localhost:8080/products?page=1&size=20'")
	})
	t.Run("in the tenant-db profile", func(t *testing.T) {
		// 示例的模块每个租户一个库；新生成的模块不分租户，表在默认库
		dir := newProject(t, "--profile", "tenant-db")
		before := migrationFiles(t, dir, "tenant")
		require.Len(t, before, 4)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		_, err = moduleNew(t, dir, moduleNewOptions{Name: "setting"}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, []string{
			"000001_" + today() + "_create_products.product.sqlite.sql",
			"000002_" + today() + "_create_settings.setting.sqlite.sql",
		}, migrationFiles(t, dir, "default"))
		assert.Equal(t, before, migrationFiles(t, dir, "tenant"), "the tenant databases keep only the profile's tables")
		assert.Contains(t, out, "Created migration files:\n  migrations/default/000001_")
		assert.Contains(t, readText(t, dir, "internal/module/product/module.go"), "a.DB.Default()")
		assert.NotContains(t, out, "--tenant-id")
	})
	t.Run("without idb in the project", func(t *testing.T) {
		// 只有 tenant-db 的项目有按租户选库的 idb；生成的模块不经过它
		dir := newProject(t)
		require.NoDirExists(t, filepath.Join(dir, "internal/infra/idb"))
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err, "the module does not go through idb")
		assert.FileExists(t, filepath.Join(dir, "internal/module/product/module.go"))
	})
	t.Run("no tenant flags", func(t *testing.T) {
		dir := newProject(t)
		t.Chdir(dir)
		for _, flag := range []string{"--with-tenant-rows", "--with-tenant-dbs"} {
			_, err := run(t, "v0.1.0", "module", "new", "product", flag)
			require.ErrorContains(t, err, "unknown flag: "+flag)
		}
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/product"))
	})
	t.Run("job", func(t *testing.T) {
		dir := newProject(t)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Job: true}, "v0.1.0")
		require.NoError(t, err)
		assert.Contains(t, readText(t, dir, "internal/module/order/module.go"), `Name:        "purge_inactive"`)
		assert.Contains(t, out, "  go run ./cmd/app job run order:purge_inactive   # delete the records inactive for more than 30 days\n")
		assert.NotContains(t, out, "--tenant-id")
	})
	t.Run("after a profile with modules", func(t *testing.T) {
		dir := newProject(t, "--profile", "standard")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
		require.NoError(t, err)
		files := migrationFiles(t, dir, "default")
		require.Len(t, files, 3)
		assert.Equal(t, "000003_"+today()+"_create_products.product.sqlite.sql", files[2])
		assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\tlending.Module(),\n\t\t\tproduct.Module(),\n")
	})
	t.Run("plural", func(t *testing.T) {
		dir := newProject(t)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "person", Plural: "people"}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, []string{"000001_" + today() + "_create_people.person.sqlite.sql"}, migrationFiles(t, dir, "default"))
		assert.Contains(t, readText(t, dir, "internal/module/person/entry/http.go"), `"/people/{id}"`)
		assert.Contains(t, out, "curl 'localhost:8080/people?page=1&size=20' ")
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
	const okConfig = "database:\n  default:\n    default:\n      driver: sqlite\n"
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
		{name: "directory Go skips", opts: moduleNewOptions{Name: "testdata"}, wantErr: `invalid name "testdata"`},
		{name: "platform file name", opts: moduleNewOptions{Name: "app_ios"}, wantErr: "Go reads the end of the file name app_ios.go"},
		{name: "same file as data.go", opts: moduleNewOptions{Name: "data"}, wantErr: "two of the generated files would be internal/module/data/data/data.go"},
		{name: "same file as doc.go", opts: moduleNewOptions{Name: "doc"}, wantErr: "two of the generated files would be internal/module/doc/biz/doc.go"},
		{name: "same file as event.go", opts: moduleNewOptions{Name: "event", Queue: true}, setup: func(t *testing.T, dir string) {
			writeText(t, dir, projectFile, "db: sqlite\nqueue: database\n")
		}, wantErr: "two of the generated files would be internal/module/event/service/event.go"},
		{name: "same declaration as the sample", opts: moduleNewOptions{Name: "status_active"}, wantErr: "the generated code would declare StatusActive twice"},
		{name: "reserved table name", opts: moduleNewOptions{Name: "value"}, wantErr: `the table would be named "values", which is a reserved word in SQLite`},
		{name: "reserved --plural", opts: moduleNewOptions{Name: "person", Plural: "order"}, wantErr: `the table would be named "order"`},
		{name: "no go.mod", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, "go.mod"))) }, wantErr: "go.mod not found in the current directory"},
		{name: "no module path", setup: func(t *testing.T, dir string) { writeText(t, dir, "go.mod", "go 1.27\n") }, wantErr: "module path not found in go.mod"},
		{name: "no project file", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, projectFile))) }, target: errNoProjectFile},
		{name: "no config", setup: func(t *testing.T, dir string) {
			require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
		},
			target: errMissingConfig, wantErr: "config/config.yaml not found"},
		{name: "invalid config", setup: func(t *testing.T, dir string) { writeText(t, dir, "config/config.yaml", "database: [\n") }, wantErr: "config/config.yaml: "},
		{name: "no connections in the default group", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "config/config.yaml", "database:\n  queue:\n    default:\n      driver: sqlite\n")
		}, target: errMissingConfig, wantErr: "no connections in database.default"},
		{name: "driver mismatch", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "config/config.yaml", strings.Replace(okConfig, "driver: sqlite", "driver: mysql", 1))
		}, target: errMissingConfig, wantErr: "database.default.default uses driver mysql, but .drugox.yaml says db: sqlite"},
		// 报错要说明已有的项目怎么加队列：用 queue add
		{name: "queue without a queue", opts: moduleNewOptions{Queue: true}, target: errMissingConfig,
			wantErr: "--with-queue needs a message queue, but .drugox.yaml says queue: none; to add one to this project, run drugox queue add database (or kafka)"},
		// --no-save-config 只跳过 config/config.yaml，.drugox.yaml 里的能力照样检查
		{name: "queue without a queue, not saving the config", opts: moduleNewOptions{Queue: true, NoSaveConfig: true}, target: errMissingConfig,
			wantErr: "--with-queue needs a message queue, but .drugox.yaml says queue: none"},
		{name: "consume without a queue", opts: moduleNewOptions{Consume: "mall.order.due"}, target: errMissingConfig,
			wantErr: "--consume needs a message queue, but .drugox.yaml says queue: none"},
		{name: "consume with a bad topic", opts: moduleNewOptions{Consume: "mall order"}, wantErr: `invalid topic "mall order" in --consume`},
		{name: "consume with other features", opts: moduleNewOptions{Consume: "mall.order.due", Queue: true, Job: true, Plural: "people"},
			wantErr: "it cannot be used with --with-queue, --with-job, --plural"},
		{name: "consume without the queue command", opts: moduleNewOptions{Consume: "mall.order.due"}, setup: func(t *testing.T, dir string) {
			writeText(t, dir, projectFile, "db: sqlite\nqueue: database\n")
			withCommands(t, dir)
		}, target: errMissingConfig, wantErr: "--consume needs the queue command in the app"},
		{name: "job command not attached", opts: moduleNewOptions{Job: true}, setup: func(t *testing.T, dir string) {
			withCommands(t, dir, "serve", "queue")
		}, target: errMissingConfig, wantErr: "--with-job needs the job command in the app, but BuiltinCommands in cmd/app/main.go does not list it"},
		{name: "queue command not attached", opts: moduleNewOptions{Queue: true}, setup: func(t *testing.T, dir string) {
			writeText(t, dir, projectFile, "db: sqlite\nqueue: database\n")
			withCommands(t, dir)
		}, target: errMissingConfig, wantErr: "--with-queue needs the queue command in the app"},
		{name: "module directory exists", setup: func(t *testing.T, dir string) { writeText(t, dir, "internal/module/product/notes.md", "mine") },
			target: errModuleExists, wantErr: "module directory already exists: internal/module/product"},
		{name: "migration exists", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "migrations/default/000001_20261201_create_products.product._.sql", "")
		}, target: errModuleExists, wantErr: "migrations of module product already exist: migrations/default/000001_20261201_create_products.product._.sql"},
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
	t.Run("reserved table name with another --plural", func(t *testing.T) {
		dir := newProject(t)
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "value", Plural: "value_list"}, "v0.1.0")
		require.NoError(t, err)
	})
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
	config := readText(t, dir, "config/config.yaml")
	migration := "migrations/default/000001_20261201_create_products.product.sqlite.sql"
	// 上次中断时留下的：模块目录、迁移、暂存目录、改过的 main.go 和配置文件，以及记录
	writeText(t, dir, "internal/module/product/module.go", "package product\n")
	writeText(t, dir, migration, "CREATE TABLE products (id INTEGER);\n")
	writeText(t, dir, ".drugox/tmp/module-product-1/module/x.go", "package x\n")
	writeText(t, dir, "cmd/app/main.go", main+"// registered\n")
	writeText(t, dir, "config/config.yaml", config+"# queue added\n")
	journal, err := json.Marshal(pending{
		Module: "product", Dir: "internal/module/product", Migrations: []string{migration},
		Stage: ".drugox/tmp/module-product-1", Edits: []fileEdit{
			{File: "cmd/app/main.go", Before: main, After: main + "// registered\n"},
			{File: "config/config.yaml", Before: config, After: config + "# queue added\n"},
		},
	})
	require.NoError(t, err)
	writeText(t, dir, ".drugox/pending/module-product.json", string(journal))
	// 记录里不在 module new 目录下的路径不删
	writeText(t, dir, "keep.sql", "mine")
	writeText(t, dir, "internal/module/other/module.go", "package other\n")
	evil, err := json.Marshal(pending{
		Module: "other", Dir: "internal/module/../../keep.sql", Migrations: []string{"../keep.sql", "migrations/../keep.sql"},
		Stage: "../keep.sql", Edits: []fileEdit{{File: "keep.sql", Before: "lost", After: "mine"}},
	})
	require.NoError(t, err)
	writeText(t, dir, ".drugox/pending/module-other.json", string(evil))

	out, err := moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.NoError(t, err)
	assert.Contains(t, out, "Rolled back the interrupted module new product: removed internal/module/product and its migrations "+migration+"\n")
	assert.Equal(t, []string{"000001_" + today() + "_create_products.product.sqlite.sql"}, migrationFiles(t, dir, "default"), "the old migration is removed and the number is reused")
	assert.ElementsMatch(t, productFiles, listFiles(t, filepath.Join(dir, "internal/module/product")))
	assert.Equal(t, 1, strings.Count(readText(t, dir, "cmd/app/main.go"), "product.Module()"))
	assert.NotContains(t, readText(t, dir, "cmd/app/main.go"), "// registered")
	assert.Equal(t, config, readText(t, dir, "config/config.yaml"), "the config file is restored")
	assert.Equal(t, "mine", readText(t, dir, "keep.sql"), "only main.go and the config file are restored")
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

// queueFiles 是 --with-queue 时样板 product 生成的文件，相对模块目录：多了事件和消费者。
var queueFiles = append(slices.Clone(productFiles),
	"service/event.go", "service/event_test.go", "entry/consumer.go", "entry/consumer_test.go")

func TestModuleNewQueue(t *testing.T) {
	dir := newProject(t, "--queue", "database")
	config := readText(t, dir, "config/config.yaml")
	out, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
	require.NoError(t, err)

	module := filepath.Join(dir, "internal/module/order")
	var want []string
	for _, f := range queueFiles {
		want = append(want, strings.ReplaceAll(f, "product", "order"))
	}
	assert.ElementsMatch(t, want, listFiles(t, module))
	for _, f := range listFiles(t, module) {
		text := readText(t, module, f)
		for _, s := range []string{"product", "Product", "PRODUCT", "drugox/templates", "//go:build drugox_", "drugox:"} {
			assert.NotContains(t, text, s, f)
		}
	}
	assert.Contains(t, readText(t, module, "module.go"), `topicCreated = "order.created"`)
	assert.Equal(t, []string{"000001_" + today() + "_create_orders.order.sqlite.sql"}, migrationFiles(t, dir, "default"))

	after := readText(t, dir, "config/config.yaml")
	require.True(t, strings.HasPrefix(after, strings.Split(config, "    poll_interval")[0]), "the config before the queue connection is kept")
	assert.Contains(t, after, "\n# 多个应用或环境共用一个 Kafka 或队列库时，topic、消费组的名字要不同：前面加上应用名，如 demo.order.created，\n")
	assert.Contains(t, after, "    topics:\n      - name: order.created                 # ")
	assert.Contains(t, after, "    consumers:\n      - group_id: order.audit               # ")
	assert.NotContains(t, after, "acks:", "a database queue has no Kafka settings")
	cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{
		"topics": {"order.created", "order.audit.dlq"}, "producers": {"order"}, "consumers": {"order.audit"},
	}, existingQueueNames(cfg, "main"))
	assert.Equal(t, "order.audit.dlq", lookup(lookup(cfg, "queue").([]any)[0], "consumers").([]any)[0].(map[string]any)["dead_letter_topic"])

	assert.Contains(t, out, "Generated module order in internal/module/order (24 files)\n")
	assert.Contains(t, out, "Added to the queue connection main in config/config.yaml:\n"+
		"  + topics: order.created, order.audit.dlq\n  + producers: order\n  + consumers: order.audit\n")
	assert.Contains(t, out, "Next steps:\n  if other apps or environments use the same Kafka or queue database, first prefix the topic and consumer group names "+
		"with the app name, in config/config.yaml and internal/module/order/module.go\n"+
		"  make init      # apply the new migration, create the topics and the consumer group\n")
	assert.Contains(t, out, "  make consumer  # in another terminal: handle the created events\n")

	// 第二个模块接在已有的列表后面；不带 --with-queue 时不改配置
	_, err = moduleNew(t, dir, moduleNewOptions{Name: "invoice", Queue: true}, "v0.1.0")
	require.NoError(t, err)
	config = readText(t, dir, "config/config.yaml")
	_, err = moduleNew(t, dir, moduleNewOptions{Name: "product", Job: true}, "v0.1.0")
	require.NoError(t, err)
	assert.Equal(t, config, readText(t, dir, "config/config.yaml"), "a module without --with-queue does not change the config")
	cfg, err = readYAML(filepath.Join(dir, "config/config.yaml"))
	require.NoError(t, err)
	assert.Equal(t, map[string][]string{
		"topics":    {"order.created", "order.audit.dlq", "invoice.created", "invoice.audit.dlq"},
		"producers": {"order", "invoice"}, "consumers": {"order.audit", "invoice.audit"},
	}, existingQueueNames(cfg, "main"))
	assert.Equal(t, 1, strings.Count(config, "    topics:\n"))
}

func TestModuleNewQueueVariants(t *testing.T) {
	t.Run("kafka", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka")
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.NoError(t, err)
		config := readText(t, dir, "config/config.yaml")
		assert.Contains(t, config, "      - name: order                         # 生产者名，代码里用它取生产者\n        delivery_timeout: 5s")
		assert.Contains(t, config, "        acks: all ")
		assert.Contains(t, out, "go run ./cmd/app order create --name test")
	})
	t.Run("after the queue profile", func(t *testing.T) {
		dir := newProject(t, "--profile", "queue")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.NoError(t, err)
		cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{
			"topics":    {"book.import", "book.importer.dlq", "order.created", "order.audit.dlq"},
			"producers": {"bookimport", "order"}, "consumers": {"book.importer", "order.audit"},
		}, existingQueueNames(cfg, "main"))
	})
	t.Run("cannot add to the config", func(t *testing.T) {
		dir := newProject(t, "--queue", "database")
		config := strings.Replace(readText(t, dir, "config/config.yaml"), "  - name: main ", "  - name: events ", 1)
		writeText(t, dir, "config/config.yaml", config)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
		assert.Contains(t, out, "Could not add the queue settings to config/config.yaml (queue has no connection named main); "+
			"the app does not start until you add these under the queue connection main:\n    topics:\n      - name: order.created ")
		assert.Contains(t, out, "    consumers:\n      - group_id: order.audit ")
		assert.DirExists(t, filepath.Join(dir, "internal/module/order"), "the module is still generated")
	})
	t.Run("no save config", func(t *testing.T) {
		// 应用的配置不在 config/config.yaml 时：不检查、不改它，打印要加的内容
		dir := newProject(t, "--queue", "database")
		require.NoError(t, os.Remove(filepath.Join(dir, "config/config.yaml")))
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true, NoSaveConfig: true}, "v0.1.0")
		require.NoError(t, err)
		assert.NoFileExists(t, filepath.Join(dir, "config/config.yaml"))
		assert.FileExists(t, filepath.Join(dir, "internal/module/order/module.go"))
		assert.Contains(t, out, "Not saved to config/config.yaml (--no-save-config); "+
			"the app does not start until its configuration has these under the queue connection main:\n    topics:\n      - name: order.created ")
		assert.Contains(t, out, "    producers:\n      - name: order ")
		assert.Contains(t, out, "    consumers:\n      - group_id: order.audit ")
		assert.NotContains(t, out, "Added to the queue connection")
	})
	t.Run("no save config keeps the config file", func(t *testing.T) {
		// 已有的同名配置也不检查：配置文件不是应用用的那份
		dir := newProject(t, "--queue", "database")
		config := readText(t, dir, "config/config.yaml")
		config = strings.Replace(config, "      poll_interval: 200ms", "      poll_interval: 200ms\n    producers:\n      - name: order\n        delivery_timeout: 5s", 1)
		writeText(t, dir, "config/config.yaml", config)
		t.Chdir(dir)
		_, err := run(t, "v0.1.0", "module", "new", "order", "--with-queue", "--no-save-config")
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
	})
	t.Run("errors", func(t *testing.T) {
		dir := newProject(t, "--queue", "database")
		config := readText(t, dir, "config/config.yaml")
		config = strings.Replace(config, "      poll_interval: 200ms", "      poll_interval: 200ms\n    producers:\n      - name: order\n        delivery_timeout: 5s", 1)
		writeText(t, dir, "config/config.yaml", config)
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.ErrorIs(t, err, errModuleExists)
		assert.ErrorContains(t, err, "config/config.yaml already has order in producers of the queue connection main")
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/order"))
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
	})
	t.Run("command", func(t *testing.T) {
		dir := newProject(t, "--queue", "database")
		t.Chdir(dir)
		out, err := run(t, "v0.1.0", "module", "new", "order", "--with-queue", "--with-job")
		require.NoError(t, err)
		assert.Contains(t, out, "Added to the queue connection main in config/config.yaml:")
	})
}

// TestModuleNewFeatures 检查 --with-* 的各种组合生成的文件和关键内容；能不能编译、测试通过由 e2e 测试检查。
// consumeFiles 是 --consume 生成的文件，相对模块目录。
var consumeFiles = []string{
	"module.go",
	"entry/doc.go", "entry/consumer.go", "entry/consumer_test.go",
	"service/doc.go", "service/receipt.go", "service/event.go", "service/event_test.go",
}

// TestModuleNewConsume 检查 --consume 只生成消费者：没有表、迁移、接口和生产者；topic、死信 topic 和消费组加进配置，
// topic 已经在配置里时不重复加。
func TestModuleNewConsume(t *testing.T) {
	const topic = "mall.order.confirm_due"
	opts := moduleNewOptions{Name: "receipt", Consume: topic}
	t.Run("kafka", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka", "--commands", "queue,config")
		out, err := moduleNew(t, dir, opts, "v0.1.0")
		require.NoError(t, err)
		module := filepath.Join(dir, "internal/module/receipt")
		assert.ElementsMatch(t, consumeFiles, listFiles(t, module))
		for _, f := range listFiles(t, module) {
			text := readText(t, module, f)
			for _, s := range []string{"product", "Product", "shop.", "drugox/templates", "drugox:", "biz.", "idb"} {
				assert.NotContains(t, text, s, f)
			}
			assert.NotRegexp(t, `(?m)^\s*// //`, text, "%s: nothing is left commented out", f)
		}
		for _, f := range []string{"module.go", "entry/doc.go", "service/doc.go"} {
			assert.Regexp(t, `^// Package (.*\n//)*.*\npackage `, readText(t, module, f), "%s: the package doc is right above the package clause", f)
		}
		assert.Contains(t, readText(t, module, "module.go"), `groupConsumer = "receipt.consumer"`)
		assert.Empty(t, migrationFiles(t, dir, "default"))
		assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\treceipt.Module(),\n")

		config := readText(t, dir, "config/config.yaml")
		assert.Contains(t, config, "    topics:\n      - name: "+topic+" ", "no blank line before the first item")
		cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{
			"topics": {topic, "receipt.consumer.dlq"}, "consumers": {"receipt.consumer"},
		}, existingQueueNames(cfg, "main"), "no producer")
		group := lookup(lookup(cfg, "queue").([]any)[0], "consumers").([]any)[0].(map[string]any)
		assert.Equal(t, []any{topic}, group["topics"])
		assert.Equal(t, "latest", group["auto_offset_reset"], "the messages already in the topic are not handled")
		assert.Equal(t, "receipt.consumer.dlq", group["dead_letter_topic"])

		assert.Contains(t, out, "Generated module receipt in internal/module/receipt (8 files)\n")
		assert.Contains(t, out, "  + topics: "+topic+", receipt.consumer.dlq\n  + consumers: receipt.consumer\n")
		assert.Contains(t, out, "  go run ./cmd/app queue topic list "+topic+"   # set its partitions and retention in config/config.yaml")
		assert.Contains(t, out, "  go run ./cmd/app queue topic create receipt.consumer.dlq ")
		assert.Contains(t, out, "  go run ./cmd/app queue consumer create receipt.consumer ")
		for _, s := range []string{"migration", "make init   ", "curl", "receipt create"} {
			assert.NotContains(t, out, s)
		}
		// 别的系统写的消息：ID 按字符串解码，输出里提醒核对
		event := readText(t, module, "service/event.go")
		assert.Contains(t, event, "\tID string `json:\"id\" validate:\"required\"`\n")
		assert.NotContains(t, event, "ID uint64")
		assert.Contains(t, readText(t, module, "service/event_test.go"), `&ReceiptEvent{ID: "7"}`)
		assert.Contains(t, out, `internal/module/receipt/service/event.go; id is decoded as a string ({"id":"1"}): if the messages have a number there ({"id":1}), change the field to uint64 (and ID: "7" in event_test.go to ID: 7), or they all fail to decode`)

		// 第二个消费者处理同一个 topic：topic 已经在配置里，只加死信 topic 和消费组
		_, err = moduleNew(t, dir, moduleNewOptions{Name: "points", Consume: topic}, "v0.1.0")
		require.NoError(t, err)
		cfg, err = readYAML(filepath.Join(dir, "config/config.yaml"))
		require.NoError(t, err)
		assert.Equal(t, map[string][]string{
			"topics": {topic, "receipt.consumer.dlq", "points.consumer.dlq"}, "consumers": {"receipt.consumer", "points.consumer"},
		}, existingQueueNames(cfg, "main"))
	})
	t.Run("topic of another module", func(t *testing.T) {
		dir := newProject(t, "--queue", "database")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.NoError(t, err)
		out, err := moduleNew(t, dir, moduleNewOptions{Name: "receipt", Consume: "order.created"}, "v0.1.0")
		require.NoError(t, err)
		assert.Contains(t, out, "  + topics: receipt.consumer.dlq\n  + consumers: receipt.consumer\n")
		assert.Contains(t, out, "  make init      # create the topics and the consumer group\n", "every topic is this app's own")
		assert.NotContains(t, out, "queue topic list")
		// order 的新建事件的 ID 是 uint64，订阅它的模块用同样的类型，否则第一条消息就解码失败进死信
		module := filepath.Join(dir, "internal/module/receipt")
		event := readText(t, module, "service/event.go")
		assert.Contains(t, event, "\tID uint64 `json:\"id\" validate:\"required\"`\n")
		assert.NotContains(t, event, "ID string")
		assert.NotRegexp(t, `(?m)^\s*// //`, event, "nothing is left commented out")
		assert.Contains(t, readText(t, module, "service/event_test.go"), "&ReceiptEvent{ID: 7}")
		assert.Contains(t, out, `its id is a number, as internal/module/order sends it ({"id":1}): add the other fields you need from internal/module/order/service/event.go`)
		assert.NotContains(t, out, "decoded as a string")
	})
	t.Run("topic sender", func(t *testing.T) {
		dir := newProject(t, "--queue", "database")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, "order", topicSender(dir, "order.created"))
		for _, topic := range []string{"order.audit", "order", "other.created", "mall.order.created", "..created", "Order.created"} {
			assert.Empty(t, topicSender(dir, topic), topic)
		}
		// 模块的事件被改成别的类型后，不再当成数字
		file := "internal/module/order/service/event.go"
		writeText(t, dir, file, strings.Replace(readText(t, dir, file), "ID uint64 `json", "ID string `json", 1))
		assert.Empty(t, topicSender(dir, "order.created"), "the event's ID is no longer a uint64")
		writeText(t, dir, file, "package")
		assert.Empty(t, topicSender(dir, "order.created"), "a file that does not parse")
	})
	t.Run("no save config", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka")
		config := readText(t, dir, "config/config.yaml")
		o := opts
		o.NoSaveConfig = true
		out, err := moduleNew(t, dir, o, "v0.1.0")
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"))
		assert.Contains(t, out, "under the queue connection main:\n    topics:\n      - name: "+topic+" ")
		assert.NotContains(t, out, "    producers:")
	})
	t.Run("dry run", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka")
		o := opts
		o.DryRun = true
		out, err := moduleNew(t, dir, o, "v0.1.0")
		require.NoError(t, err)
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/receipt"))
		assert.Contains(t, out, "Would generate module receipt in internal/module/receipt (8 files):\n")
		assert.NotContains(t, out, "Next steps")
	})
	t.Run("without data access in the project", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka")
		require.NoError(t, os.RemoveAll(filepath.Join(dir, "internal/infra")))
		_, err := moduleNew(t, dir, opts, "v0.1.0")
		require.NoError(t, err, "the module has no data of its own")
	})
	t.Run("empty flag", func(t *testing.T) {
		dir := newProject(t, "--queue", "kafka")
		t.Chdir(dir)
		_, err := run(t, "v0.1.0", "module", "new", "receipt", "--consume", "")
		require.ErrorContains(t, err, `invalid topic "" in --consume`, "an empty topic does not generate a table")
		assert.NoDirExists(t, filepath.Join(dir, "internal/module/receipt"))
	})
}

func TestModuleNewFeatures(t *testing.T) {
	tests := []struct {
		name    string
		project []string
		opts    moduleNewOptions
		noHTTP  bool // 发布的程序没有 serve，不生成 HTTP 接口
	}{
		{name: "crud"},
		{name: "no serve", project: []string{"--commands", "job,version"}, opts: moduleNewOptions{Job: true}, noHTTP: true},
		{name: "no serve queue", project: []string{"--queue", "database", "--commands", "queue,migrate"}, opts: moduleNewOptions{Queue: true}, noHTTP: true},
		{name: "queue job", project: []string{"--queue", "database"}, opts: moduleNewOptions{Queue: true, Job: true}},
		{name: "kafka queue job", project: []string{"--queue", "kafka"}, opts: moduleNewOptions{Queue: true, Job: true}},
		{name: "in the tenant-db profile", project: []string{"--profile", "tenant-db"}, opts: moduleNewOptions{Queue: true, Job: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newProject(t, tt.project...)
			opts := tt.opts
			opts.Name = "order"
			out, err := moduleNew(t, dir, opts, "v0.1.0")
			require.NoError(t, err)
			module := filepath.Join(dir, "internal/module/order")
			files := listFiles(t, module)
			assert.Equal(t, !tt.noHTTP, slices.Contains(files, "entry/http.go"), "http.go")
			assert.Equal(t, !tt.noHTTP, slices.Contains(files, "entry/http_test.go"), "http_test.go")
			assert.Equal(t, !tt.noHTTP, strings.Contains(readText(t, module, "translations/zh-CN.toml"), "Query parameter"), "translations of the HTTP errors")
			assert.Equal(t, !tt.noHTTP, strings.Contains(out, "curl"), "curl in the next steps")
			assert.Equal(t, opts.Queue, slices.Contains(files, "service/event.go"), "event.go")
			assert.Equal(t, opts.Queue, slices.Contains(files, "entry/consumer.go"), "consumer.go")
			for _, f := range files {
				text := readText(t, module, f)
				assert.NotContains(t, text, "drugox:", f)
				// 生成的模块都不分租户，不经过 idb
				assert.NotContains(t, strings.ToLower(text), "tenan", f)
				assert.NotContains(t, text, `internal/infra/idb"`, f)
			}
			main := readText(t, module, "module.go")
			assert.Equal(t, opts.Queue, strings.Contains(main, "Consumers:"), "consumers")
			assert.Equal(t, !tt.noHTTP, strings.Contains(main, "Routes:"), "routes")
			assert.Equal(t, !tt.noHTTP, strings.Contains(main, "chi"), "chi")
			assert.Equal(t, opts.Job, strings.Contains(main, "Jobs:"), "jobs")
			assert.Equal(t, opts.Job, strings.Contains(readText(t, module, "biz/order.go"), "PurgeInactive"), "purge in biz")
			// 表在应用的默认库里，没有 tenant_id 列
			assert.Contains(t, main, "a.DB.Default()")

			migrations := migrationFiles(t, dir, "default")
			require.Len(t, migrations, 1)
			sql := readText(t, dir, "migrations/default/"+migrations[0])
			assert.NotContains(t, sql, "tenant_id")
			assert.NotContains(t, sql, "drugox:")
		})
	}
}

// withCommands 在项目 dir 的 cmd/app/main.go 里写上 BuiltinCommands: names。
func withCommands(t *testing.T, dir string, names ...string) {
	t.Helper()
	src, err := setBuiltinCommands([]byte(readText(t, dir, "cmd/app/main.go")), append([]string{}, names...))
	require.NoError(t, err)
	writeText(t, dir, "cmd/app/main.go", string(src))
}

// readFS 返回 fsys 里文件 name 的内容。
func readFS(t *testing.T, fsys fs.FS, name string) string {
	t.Helper()
	data, err := fs.ReadFile(fsys, name)
	require.NoError(t, err)
	return string(data)
}

// TestModuleNewDryRun 检查 --dry-run 不改项目，列出的文件、迁移和对已有文件的修改和真正生成时一样。
func TestModuleNewDryRun(t *testing.T) {
	dir := newProject(t, "--queue", "database")
	before := map[string]string{}
	for _, f := range []string{"cmd/app/main.go", "config/config.yaml"} {
		before[f] = readText(t, dir, f)
	}
	opts := moduleNewOptions{Name: "order", Queue: true, DryRun: true}
	out, err := moduleNew(t, dir, opts, "v0.1.0")
	require.NoError(t, err)
	assert.NoDirExists(t, filepath.Join(dir, "internal/module/order"))
	assert.Empty(t, migrationFiles(t, dir, "default"))
	assert.NoDirExists(t, filepath.Join(dir, pendingDir))
	for f, text := range before {
		assert.Equal(t, text, readText(t, dir, f), f)
	}
	assert.Contains(t, out, "Would create migration files:\n  migrations/default/000001_"+today()+"_create_orders.order.sqlite.sql\n")
	assert.Contains(t, out, "Would register the module in cmd/app/main.go:\n  + import \"example.com/demo/internal/module/order\"\n  + order.Module(),\n")
	assert.Contains(t, out, "Would add to the queue connection main in config/config.yaml:\n  + topics: order.created, order.audit.dlq\n")
	assert.NotContains(t, out, "Next steps")

	opts.DryRun = false
	_, err = moduleNew(t, dir, opts, "v0.1.0")
	require.NoError(t, err)
	files := listFiles(t, filepath.Join(dir, "internal/module/order"))
	var listed []string
	for _, f := range files {
		listed = append(listed, "  internal/module/order/"+f+"\n")
	}
	slices.Sort(listed)
	assert.Contains(t, out, fmt.Sprintf("Would generate module order in internal/module/order (%d files):\n%s", len(files), strings.Join(listed, "")),
		"the listed files are the generated ones")

	// 检查照样做：重名时报错
	opts.DryRun = true
	_, err = moduleNew(t, dir, opts, "v0.1.0")
	require.ErrorIs(t, err, errModuleExists)
}
