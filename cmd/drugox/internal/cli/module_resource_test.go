package cli

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates"
)

// resourceAdd 算出给项目 dir 的模块加资源要做的改动（planResource），写进项目，返回计划；算不出来时什么都不写。
// 和命令一样，应用没有 serve（cmd/app/main.go 的 BuiltinCommands 里没有它）时不生成 HTTP 接口。
func resourceAdd(t *testing.T, dir string, opts resourceAddOptions) (*resourcePlan, error) {
	t.Helper()
	mod, s, err := readProject(t.Context(), dir)
	require.NoError(t, err)
	commands, filtered := projectCommands(dir)
	opts.NoHTTP = filtered && !slices.Contains(commands, "serve")
	p, err := planResource(t.Context(), dir, mod.path, s, opts, time.Now())
	if err != nil {
		return nil, err
	}
	require.NoError(t, p.files.apply(dir))
	return p, nil
}

// orderProject 生成一个空项目，里面有 module new 生成的模块 order，返回项目目录。
func orderProject(t *testing.T, args ...string) string {
	t.Helper()
	dir := newProject(t, args...)
	_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
	require.NoError(t, err)
	return dir
}

// assertUniqueDecls 检查项目 dir 的模块目录 module 里，每个包的包级名字都只声明了一次。
func assertUniqueDecls(t *testing.T, dir, module string) {
	t.Helper()
	for _, pkg := range resourcePackages {
		files, tests, err := readGoDir(dir, path.Join(module, pkg))
		require.NoError(t, err, "the files of %s parse", pkg)
		declared := map[string]string{} // 包名.名字 → 声明它的文件
		for _, f := range append(files, tests...) {
			for _, d := range f.ast.Decls {
				for _, name := range declNames(d) {
					if name == "_" {
						continue
					}
					key := f.ast.Name.Name + "." + name
					assert.Empty(t, declared[key], "%s is declared again in %s", key, f.name)
					declared[key] = f.name
				}
			}
		}
	}
}

// TestResourceNames 检查样板 product 渲染出的每个文件、每个包级名字在 module resource add 里都有着落：
// 文件在 resourceFiles 里或者是有意不要的；名字带着资源名（随词形换成新资源的）、在改名的表 resourceRenamed 里、
// 在共用工具的表 resourceShared 里，或者是 _。两张表里也没有样板已经不用的名字。样板改了名字、加了文件时这里失败，提醒改表。
func TestResourceNames(t *testing.T) {
	sample := templates.SampleModule
	wanted := map[string]bool{} // 新资源要的样板文件
	for _, rf := range resourceFiles(sample) {
		wanted[rf.sample] = true
	}
	for _, on := range [][]string{{templates.FeatureCRUD}, {templates.FeatureCRUD, templates.FeatureHTTP}} {
		t.Run(strings.Join(on, "+"), func(t *testing.T) {
			mk := fileMaker{src: templates.Module(), r: strings.NewReplacer(), tags: stack{DB: "sqlite"}.tags(), features: newFeatureSet(on...)}
			files, err := renderResourceSample(mk)
			require.NoError(t, err)
			require.NotEmpty(t, files)

			declared := map[string][]string{} // 包 → 渲染出的文件声明的包级名字
			for name, src := range files {
				pkg := path.Dir(name)
				switch {
				case path.Ext(name) != ".go":
					assert.Equal(t, "translations", pkg, "%s: only the translations are not Go files", name)
					continue
				case name == "module.go":
					continue // 接线在 module_resource_register.go
				}
				assert.Contains(t, resourcePackages, pkg, "%s: a package that module resource add does not know", name)
				// doc.go 只在目标的目录没有 Go 文件时加；data/data.go 是模块共用的，新资源不带
				assert.True(t, wanted[name] || path.Base(name) == "doc.go" || name == "data/data.go",
					"%s: add the file to resourceFiles, or leave it out on purpose", name)

				f, err := parseGoFile(name, src)
				require.NoError(t, err)
				for _, d := range f.ast.Decls {
					for _, declName := range declNames(d) {
						declared[pkg] = append(declared[pkg], declName)
						// 方法看它的类型：类型有着落，方法就跟着类型走
						typ, _, _ := strings.Cut(declName, ".")
						_, renamed := resourceRenamed[pkg][typ]
						own := strings.Contains(typ, sample) || strings.Contains(typ, camel(sample))
						assert.True(t, typ == "_" || own || renamed || slices.Contains(resourceShared[pkg], typ),
							"%s declares %s: it has to carry the resource name, or be listed in resourceRenamed or resourceShared", name, declName)
					}
				}
			}
			if !slices.Contains(on, templates.FeatureHTTP) {
				return // HTTP 接口的名字要打开 http 才渲染出来，表只和功能全开的样板对
			}
			for pkg, names := range resourceRenamed {
				assert.Contains(t, resourcePackages, pkg)
				for from, to := range names {
					assert.Contains(t, declared[pkg], from, "resourceRenamed lists %s in %s, which the sample module no longer declares", from, pkg)
					assert.NotContains(t, resourceShared[pkg], from, "%s in %s is both renamed and shared", from, pkg)
					assert.True(t, strings.Contains(to, sample) || strings.Contains(to, camel(sample)),
						"%s: the new name %s has to carry the sample's resource name, which becomes the new resource's", from, to)
					assert.NotContains(t, declared[pkg], to, "the new name %s is already declared in %s of the sample module", to, pkg)
				}
			}
			for pkg, names := range resourceShared {
				assert.Contains(t, resourcePackages, pkg)
				for _, name := range names {
					assert.Contains(t, declared[pkg], name, "resourceShared lists %s in %s, which the sample module no longer declares", name, pkg)
				}
			}
			for _, name := range resourceNoProse {
				assert.True(t, slices.ContainsFunc(resourcePackages, func(pkg string) bool { _, ok := resourceRenamed[pkg][name]; return ok }),
					"resourceNoProse lists %s, which resourceRenamed does not rename", name)
			}
		})
	}
}

// TestResourcePlan 检查 planResource 算出的文件：新资源的代码、迁移和要补的译文都齐，名字不和模块已有的重复，
// 模块已有的文件只有翻译文件会被补上条目。这里不编译生成的项目，编译和运行在端到端测试里。
func TestResourcePlan(t *testing.T) {
	t.Run("a generated module", func(t *testing.T) {
		dir := orderProject(t)
		before := projectFiles(t, dir)
		p, err := resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "order_item"})
		require.NoError(t, err)
		after := projectFiles(t, dir)

		const module = "internal/module/order/"
		migration := "migrations/default/000002_" + today() + "_create_order_items.order.sqlite.sql"
		created := []string{
			module + "biz/order_item.go", module + "biz/order_item_test.go",
			module + "biz/biztest/order_item.go", module + "biz/biztest/order_item_test.go",
			module + "data/order_item.go", module + "data/order_item_test.go",
			module + "service/order_item.go", module + "service/order_item_test.go",
			module + "entry/order_item_http.go", module + "entry/order_item_http_test.go",
			module + "entry/order_item_cmd.go", module + "entry/order_item_cmd_test.go",
			migration,
		}
		var want []string
		for _, f := range created {
			want = append(want, "+"+f)
		}
		// 模块的 service/imports_test.go 和各层的 doc.go 已经有了，不再加；翻译文件的条目和样板的一样，不用补
		assert.ElementsMatch(t, want, changedFiles(before, after), "only new files: nothing that exists is changed")
		assert.Equal(t, created, p.files.created)
		assert.Empty(t, p.files.edits)
		assert.Equal(t, []string{migration}, p.migrations)
		assert.Equal(t, resourceNames{module: "order", forms: forms{singular: "order_item", plural: "order_items"}}, p.names)
		assert.Equal(t, "internal/module/order", p.dir)
		assert.Equal(t, "internal/module/order/module.go", p.moduleFile)
		assert.True(t, p.http)

		for _, f := range created {
			text := after[f]
			for _, s := range []string{"product", "Product", "drugox:", "drugox/templates", "internal/module/order_item"} {
				assert.NotContains(t, text, s, f)
			}
			if path.Ext(f) == ".go" {
				assertGofmt(t, []byte(text))
				// 模块共用的工具已经有了，新文件里不再带
				for _, s := range []string{"func parseID(", "func queryInt(", "func printJSON(", "func NewData(", "func now(",
					"func decode[", "func serve(", "func zhContext(", "func fieldErrors(", "ErrStorage = ", "// Package "} {
					assert.NotContains(t, text, s, f)
				}
			}
		}
		assertUniqueDecls(t, dir, "internal/module/order")

		// 和模块已有的代码会重名的名字带上了资源名，引用它们的地方跟着改
		biz := after[module+"biz/order_item.go"]
		assert.Contains(t, biz, `ErrOrderItemNotFound = errors.New("order_item: not found")`)
		assert.Contains(t, biz, "\tOrderItemStatusActive = \"active\"\n")
		assert.Contains(t, biz, "cmp.Or(p.Page, defaultOrderItemPage), cmp.Or(p.Size, defaultOrderItemSize)")
		assert.Contains(t, biz, "// ErrOrderItemNotFound 表示记录不存在", "the doc comment follows the name")
		assert.Contains(t, biz, "记录不存在返回 ErrOrderItemNotFound。", "the names in comments follow too")
		data := after[module+"data/order_item.go"]
		assert.Contains(t, data, `func (orderItemRecord) TableName() string { return "order_items" }`)
		assert.Contains(t, data, "func toOrderItemRecord(p *biz.OrderItem) orderItemRecord {")
		assert.Contains(t, data, "func findOrderItem(db *gorm.DB, id uint64) (orderItemRecord, error) {")
		assert.Contains(t, data, "biz.ErrOrderItemNotFound")
		assert.Contains(t, data, "rec.CreatedAt = now()", "the module's own now is used")
		assert.Contains(t, data, `"example.com/demo/internal/module/order/biz"`, "the packages of the module are imported, not those of a module order_item")
		assert.Contains(t, data, `fmt.Errorf("order_item: create: %w", err)`, "error messages are prefixed with the resource")
		assert.Contains(t, after[module+"data/order_item_test.go"], "func TestOrderItemRepo(t *testing.T) {")
		assert.Contains(t, after[module+"data/order_item_test.go"], `"example.com/demo/internal/infra/idbtest"`)
		biztest := after[module+"biz/biztest/order_item.go"]
		assert.True(t, strings.HasPrefix(biztest, "package biztest\n"), "the package is already documented in repo.go")
		assert.Contains(t, biztest, "type OrderItemRepo struct {")
		assert.Contains(t, biztest, "func NewOrderItemRepo(items ...biz.OrderItem) *OrderItemRepo {")
		assert.Contains(t, biztest, "return nil, ErrStorage", "the module's own ErrStorage is used")
		assert.NotContains(t, biztest, "\t\"errors\"\n", "the import that only the removed ErrStorage used is gone")
		svcTest := after[module+"service/order_item_test.go"]
		assert.Contains(t, svcTest, "func newOrderItemService(t *testing.T) (*OrderItemService, *biztest.OrderItemRepo) {")
		assert.Contains(t, svcTest, "biztest.NewOrderItemRepo(biz.OrderItem{Name: \"First\"}")
		http := after[module+"entry/order_item_http.go"]
		assert.Contains(t, http, "func NewOrderItemHTTP(svc *service.OrderItemService) *OrderItemHTTP {")
		assert.Contains(t, http, "func orderItemHTTPError(ctx context.Context, err error) error {")
		assert.Contains(t, http, `r.Get("/order_items/{id}", mhttpx.Handle(h.get))`)
		assert.Contains(t, http, "id, err := parseID(r)", "the module's own parseID is used")
		assert.Contains(t, http, `"github.com/go-chi/chi/v5"`, "chi is still used by Routes")
		cmd := after[module+"entry/order_item_cmd.go"]
		assert.Contains(t, cmd, "func OrderItemCommand(lctx context.Context, svc func() *service.OrderItemService) *cobra.Command {")
		assert.Contains(t, cmd, "\t\tUse:   \"order_item\",\n", "the command is named after the resource")
		assert.Contains(t, cmd, "cmd.AddCommand(createOrderItemCommand(lctx, svc), getOrderItemCommand(lctx, svc), listOrderItemCommand(lctx, svc))")
		assert.Contains(t, cmd, "return orderItemCmdError(ctx, err)")
		assert.NotContains(t, cmd, `"encoding/json"`, "the import that only the removed printJSON used is gone")
		cmdTest := after[module+"entry/order_item_cmd_test.go"]
		assert.Contains(t, cmdTest, "var orderItemSeed = []biz.OrderItem{")
		assert.Contains(t, cmdTest, "repo := biztest.NewOrderItemRepo(orderItemSeed...)")
		assert.Contains(t, cmdTest, "cmd := OrderItemCommand(t.Context(), func() *service.OrderItemService { return svc })")
		assert.Contains(t, after[module+"entry/order_item_http_test.go"], "serve(newOrderItemTestRouter(t, biztest.NewOrderItemRepo(orderItemSeed...)), tt.method, tt.target, tt.body)")
		assert.Contains(t, after[migration], "CREATE TABLE order_items (")

		// 再加一个资源：共用的工具现在有的在第一个资源的文件里，照样只有一份
		before = after
		p, err = resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "order_refund"})
		require.NoError(t, err)
		after = projectFiles(t, dir)
		for _, c := range changedFiles(before, after) {
			assert.True(t, strings.HasPrefix(c, "+"), "%s: only new files", c)
		}
		assert.Len(t, p.files.created, len(created))
		assert.Equal(t, []string{"migrations/default/000003_" + today() + "_create_order_refunds.order.sqlite.sql"}, p.migrations)
		assertUniqueDecls(t, dir, "internal/module/order")
		docs := 0
		for name, text := range after {
			if strings.HasPrefix(name, module+"biz/biztest/") {
				docs += strings.Count(text, "// Package biztest")
			}
		}
		assert.Equal(t, 1, docs, "the package biztest is documented once")
	})

	t.Run("an example module", func(t *testing.T) {
		dir := newProject(t, "--profile", "lite")
		before := projectFiles(t, dir)
		p, err := resourceAdd(t, dir, resourceAddOptions{Module: "book", Resource: "book_tag"})
		require.NoError(t, err)
		after := projectFiles(t, dir)

		const module = "internal/module/book/"
		const translations = module + "translations/zh-CN.toml"
		changed := changedFiles(before, after)
		for _, c := range changed {
			assert.True(t, strings.HasPrefix(c, "+") || c == "~"+translations, "%s: the only file that is changed is the translation file", c)
		}
		// book 没有 biztest 包，service 也没有测试：包文档和检查导入的测试跟着新资源来
		assert.Contains(t, changed, "+"+module+"service/imports_test.go")
		assert.Contains(t, after[module+"service/imports_test.go"], "func TestNoTransportImports(t *testing.T) {")
		assert.True(t, strings.HasPrefix(after[module+"biz/biztest/book_tag.go"], "// Package biztest "), "the first file of the package documents it")
		assert.NotContains(t, after[module+"biz/biztest/book_tag_test.go"], "// Package ")
		for _, c := range changed {
			assert.NotEqual(t, "doc.go", path.Base(c), "%s: every layer of book already has its doc.go", c)
		}
		assertUniqueDecls(t, dir, "internal/module/book")

		// book 没有的共用工具留在样板声明它的那个文件对应的新文件里，整个模块各只有一份
		for file, decls := range map[string][]string{
			"entry/book_tag_http.go":      {"\nfunc parseID(", "\nfunc queryInt("},
			"entry/book_tag_cmd.go":       {"\nfunc printJSON("},
			"entry/book_tag_http_test.go": {"\nfunc decode[", "\nfunc serve("},
			"entry/book_tag_cmd_test.go":  {"\nfunc zhContext("},
			"biz/book_tag_test.go":        {"\nfunc fieldErrors("},
			"biz/biztest/book_tag.go":     {"\nvar ErrStorage = "},
		} {
			for _, decl := range decls {
				assert.Contains(t, after[module+file], decl, file)
				n := 0
				for name, text := range after {
					if strings.HasPrefix(name, module) {
						n += strings.Count(text, decl)
					}
				}
				assert.Equal(t, 1, n, "%s is declared once in the module", strings.TrimSpace(decl))
			}
		}
		// book 自己的名字都还在，新资源的另起名字
		assert.Contains(t, after[module+"entry/http.go"], "func httpError(ctx context.Context, err error) error {")
		assert.Contains(t, after[module+"entry/book_tag_http.go"], "func bookTagHTTPError(ctx context.Context, err error) error {")
		assert.Contains(t, after[module+"data/book_tag.go"], "type bookTagRecord struct {")
		assert.Contains(t, after[module+"data/book_tag.go"], `"example.com/demo/internal/module/book/biz"`)

		// 翻译文件只补 book 没有的条目，原来的每一行都在，条目还是按原文排的：以后 make lang 不会重排
		require.Contains(t, changed, "~"+translations)
		assertOnlyAdded(t, before[translations], after[translations], translations)
		require.Len(t, p.files.edits, 1)
		assert.Equal(t, translations, p.files.edits[0].File)
		for _, id := range []string{
			"Create a record and print it as JSON", "Create, get and list records of this module", "Print a page of records as JSON",
			"Print a record as JSON", "Record not found", "description, at most 2000 characters", "name, required, at most 100 characters",
			"records per page, 1 to 100; 0 or unset means 20", "status: active or inactive (default active)",
		} {
			assert.NotContains(t, before[translations], `["`+id+`"]`)
			assert.Equal(t, 1, strings.Count(after[translations], "[\""+id+"\"]\nother = \""), id)
		}
		for _, id := range []string{"Invalid ID", "Query parameter {{.Name}} must be an integer", "Book not found"} {
			assert.Equal(t, 1, strings.Count(after[translations], `["`+id+`"]`), "%s was there and is not added again", id)
		}
		var ids []string
		for line := range strings.Lines(after[translations]) {
			if id, ok := translationHeader(line); ok {
				ids = append(ids, id)
			}
		}
		assert.True(t, slices.IsSorted(ids), "the entries stay sorted by ID, as lang extract writes them: %q", ids)
		assert.NotContains(t, after[translations], "\n\n\n", "one blank line between entries")
		assert.True(t, strings.HasSuffix(after[translations], "\"\n"), "the file ends with its last entry")

		// 迁移放在 book 的迁移所在的分组，接在后面
		require.Len(t, p.migrations, 1)
		assert.Equal(t, "migrations/default/000002_"+today()+"_create_book_tags.book.sqlite.sql", p.migrations[0])
		assert.Contains(t, after[p.migrations[0]], "CREATE TABLE book_tags (")
	})

	t.Run("plural", func(t *testing.T) {
		dir := orderProject(t)
		p, err := resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "person", Plural: "people"})
		require.NoError(t, err)
		assert.Equal(t, forms{singular: "person", plural: "people"}, p.names.forms)
		const module = "internal/module/order/"
		assert.Contains(t, readText(t, dir, module+"data/person.go"), `func (personRecord) TableName() string { return "people" }`)
		assert.Contains(t, readText(t, dir, module+"entry/person_http.go"), `r.Get("/people", mhttpx.Handle(h.list))`)
		assert.Contains(t, readText(t, dir, module+"entry/person_cmd.go"), "\t\tUse:   \"person\",\n")
		migration := "migrations/default/000002_" + today() + "_create_people.order.sqlite.sql"
		assert.Equal(t, []string{migration}, p.migrations)
		assert.Contains(t, readText(t, dir, migration), "CREATE TABLE people (")
	})

	t.Run("an app without serve", func(t *testing.T) {
		dir := newProject(t)
		withCommands(t, dir, "migrate")
		_, err := moduleNew(t, dir, moduleNewOptions{Name: "order"}, "v0.1.0")
		require.NoError(t, err)
		const module = "internal/module/order/"
		require.NoFileExists(t, filepath.Join(dir, module, "entry/http.go"), "the module has no HTTP interface either")
		// 翻译文件清空：新资源的条目都要补进去
		writeText(t, dir, module+"translations/zh-CN.toml", "")

		p, err := resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "order_item"})
		require.NoError(t, err)
		assert.False(t, p.http)
		for _, f := range p.files.created {
			assert.NotContains(t, f, "_http", "no HTTP interface without serve")
		}
		assert.Contains(t, p.files.created, module+"entry/order_item_cmd.go")
		assert.Contains(t, p.files.created, module+"entry/order_item_cmd_test.go")
		assertUniqueDecls(t, dir, "internal/module/order")
		got := readText(t, dir, module+"translations/zh-CN.toml")
		assert.Contains(t, got, "[\"Record not found\"]\nother = \"记录不存在\"\n")
		assert.Contains(t, got, `["Invalid ID"]`)
		assert.NotContains(t, got, "Query parameter", "the text of the HTTP interface is not added")
		assert.True(t, strings.HasPrefix(got, `["Create a record and print it as JSON"]`), "no blank line before the first entry of an empty file")
	})

	t.Run("migration group", func(t *testing.T) {
		// 模块的迁移不在默认分组：新表跟着模块的迁移走，序号接在那个分组后面
		dir := orderProject(t)
		existing := migrationFiles(t, dir, "default")
		require.Len(t, existing, 1)
		from := filepath.Join(dir, "migrations", "default", existing[0])
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "migrations", "shop"), 0o755))
		require.NoError(t, os.Rename(from, filepath.Join(dir, "migrations", "shop", existing[0])))
		p, err := resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "order_item"})
		require.NoError(t, err)
		assert.Equal(t, []string{"migrations/shop/000002_" + today() + "_create_order_items.order.sqlite.sql"}, p.migrations)
		assert.Empty(t, migrationFiles(t, dir, "default"))

		// 模块还没有迁移：放默认分组
		dir = orderProject(t)
		existing = migrationFiles(t, dir, "default")
		require.Len(t, existing, 1)
		require.NoError(t, os.Remove(filepath.Join(dir, "migrations", "default", existing[0])))
		p, err = resourceAdd(t, dir, resourceAddOptions{Module: "order", Resource: "order_item"})
		require.NoError(t, err)
		assert.Equal(t, []string{"migrations/default/000001_" + today() + "_create_order_items.order.sqlite.sql"}, p.migrations)
	})
}

// TestResourcePlanErrors 检查加不了的情况：错误说明原因，项目的文件一个都不动。
func TestResourcePlanErrors(t *testing.T) {
	const module = "internal/module/order/"
	orderItem := resourceAddOptions{Module: "order", Resource: "order_item"}
	// replace 把项目 dir 里文件 name 的 old 换成 new，old 要正好出现一次。
	replace := func(t *testing.T, dir, name, old, new string) {
		t.Helper()
		src := readText(t, dir, name)
		require.Equal(t, 1, strings.Count(src, old), "%s has %q once", name, old)
		writeText(t, dir, name, strings.Replace(src, old, new, 1))
	}
	tests := []struct {
		name    string
		project func(t *testing.T) string      // 生成项目，为 nil 时是带模块 order 的空项目
		setup   func(t *testing.T, dir string) // 生成之后做的准备
		opts    resourceAddOptions             // 为空时是 orderItem
		target  error                          // 错误包装的哨兵错误；nil 表示参数不合法，没有哨兵
		wantErr []string                       // 错误信息里要有的内容
	}{
		{name: "module not found", opts: resourceAddOptions{Module: "payment", Resource: "payment_item"}, target: errModuleNotFound,
			wantErr: []string{"module payment not found: internal/module/payment/module.go does not exist", "the modules of this project are order"}},
		{name: "invalid resource name", opts: resourceAddOptions{Module: "order", Resource: "Order-Item"},
			wantErr: []string{`invalid name "Order-Item"`}},
		{name: "reserved resource name", opts: resourceAddOptions{Module: "order", Resource: "queue"},
			wantErr: []string{`invalid name "queue": it is used by the app`}},
		{name: "invalid module name", opts: resourceAddOptions{Module: "../order", Resource: "order_item"},
			wantErr: []string{`invalid name "../order"`}},
		{name: "invalid plural", opts: resourceAddOptions{Module: "order", Resource: "person", Plural: "People"},
			wantErr: []string{`invalid name "People"`}},
		{name: "resource named as the module", opts: resourceAddOptions{Module: "order", Resource: "order"},
			wantErr: []string{"the resource cannot have the same name as the module (order)", "e.g. order_item"}},
		{name: "resource added twice", setup: func(t *testing.T, dir string) {
			_, err := resourceAdd(t, dir, orderItem)
			require.NoError(t, err)
		}, target: errResourceExists,
			wantErr: []string{module + "biz/order_item.go already exists: module order already has the resource order_item"}},
		{name: "module named as the resource", setup: func(t *testing.T, dir string) {
			_, err := moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.1.0")
			require.NoError(t, err)
		}, target: errResourceExists,
			wantErr: []string{"module order_item already exists (internal/module/order_item)", "choose another resource name"}},
		{name: "name already declared", setup: func(t *testing.T, dir string) {
			writeText(t, dir, module+"entry/extra.go", "package entry\n\n// OrderItemCommand 是手写的代码。\nfunc OrderItemCommand() {}\n")
		}, target: errResourceExists,
			wantErr: []string{module + "entry/extra.go already declares OrderItemCommand"}},
		{name: "migration of the same name", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "migrations/archive/000001_20261201_create_order_items.legacy._.sql", "-- 手写的迁移\n")
		}, target: errResourceExists,
			wantErr: []string{"a migration named create_order_items already exists: migrations/archive/000001_20261201_create_order_items.legacy._.sql"}},
		{name: "module split by tenant", project: func(t *testing.T) string { return newProject(t, "--profile", "tenant-db") },
			opts: resourceAddOptions{Module: "book", Resource: "book_tag"}, target: errResourceMismatch,
			wantErr: []string{"module book keeps its data by tenant (see internal/module/book/data/data.go)", "docs/agent/module-resource.md"}},
		{name: "Data without a gorm.DB", setup: func(t *testing.T, dir string) {
			replace(t, dir, module+"data/data.go", "\tdb *gorm.DB\n", "\tdb func() *gorm.DB\n")
		}, target: errResourceMismatch, wantErr: []string{"keeps its data by tenant"}},
		{name: "module without a table", project: func(t *testing.T) string {
			dir := newProject(t, "--queue", "database")
			_, err := moduleNew(t, dir, moduleNewOptions{Name: "receipt", Consume: "mall.order.confirm_due"}, "v0.1.0")
			require.NoError(t, err)
			return dir
		}, opts: resourceAddOptions{Module: "receipt", Resource: "receipt_line"}, target: errResourceMismatch,
			wantErr: []string{"module receipt has no table of its own: there is no Go code in internal/module/receipt/biz", "drugox module new receipt_line"}},
		{name: "data package without now", setup: func(t *testing.T, dir string) {
			replace(t, dir, module+"data/data.go", "func now() time.Time {", "func current() time.Time {")
		}, target: errResourceMismatch, wantErr: []string{"internal/module/order/data does not declare now"}},
		{name: "NewData with other parameters", setup: func(t *testing.T, dir string) {
			replace(t, dir, module+"data/data.go", "func NewData(db *gorm.DB) *Data {", "func NewData(db *gorm.DB, _ bool) *Data {")
		}, target: errResourceMismatch,
			wantErr: []string{module + "data/data.go declares NewData as func(*gorm.DB, bool) (*Data)", "uses it as func(*gorm.DB) (*Data)"}},
		{name: "shared helper with other parameters", setup: func(t *testing.T, dir string) {
			replace(t, dir, module+"entry/cmd.go", "func printJSON(cmd *cobra.Command, v any) error {", "func printJSON(w io.Writer, v any) error {")
		}, target: errResourceMismatch,
			wantErr: []string{module + "entry/cmd.go declares printJSON as func(io.Writer, any) (error)", "uses it as func(*cobra.Command, any) (error)"}},
		{name: "no translation file", setup: func(t *testing.T, dir string) {
			require.NoError(t, os.Remove(filepath.Join(dir, module, "translations/zh-CN.toml")))
		}, target: errResourceMismatch, wantErr: []string{"module order has no " + module + "translations/zh-CN.toml"}},
		{name: "migrations in several groups", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "migrations/archive/000001_20261201_add_order_note.order._.sql", "-- 手写的迁移\n")
		}, target: errResourceMismatch,
			wantErr: []string{"the migrations of module order are in several groups of migrations (archive, default)"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var dir string
			if tt.project != nil {
				dir = tt.project(t)
			} else {
				dir = orderProject(t)
			}
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			opts := tt.opts
			if opts == (resourceAddOptions{}) {
				opts = orderItem
			}
			before := projectFiles(t, dir)
			p, err := resourceAdd(t, dir, opts)
			require.Error(t, err)
			assert.Nil(t, p)
			if tt.target != nil {
				assert.ErrorIs(t, err, tt.target)
			} else {
				assert.NotErrorIs(t, err, errResourceExists)
				assert.NotErrorIs(t, err, errResourceMismatch)
			}
			for _, want := range tt.wantErr {
				assert.Contains(t, err.Error(), want)
			}
			assert.Equal(t, before, projectFiles(t, dir), "nothing is changed")
		})
	}
}

// TestAddTranslations 检查往翻译文件里补条目的位置：按原文的字节序插在已有的条目之间，已有的内容原样留着。
func TestAddTranslations(t *testing.T) {
	entry := func(id, text string) string { return "[\"" + id + "\"]\nother = \"" + text + "\"\n" }
	sample := entry("Apple", "苹果") + "\n" + entry("Mango", "芒果") + "\n" + entry("Zebra", "斑马") + "\n" + entry("apple", "小写的苹果")
	tests := []struct {
		name   string
		before string
		want   string
	}{
		{name: "empty file", before: "", want: sample},
		{name: "all there", before: entry("Zebra", "马") + "\n" + entry("Apple", "果") + "\n" + entry("apple", "a") + "\n" + entry("Mango", "m"),
			want: entry("Zebra", "马") + "\n" + entry("Apple", "果") + "\n" + entry("apple", "a") + "\n" + entry("Mango", "m")},
		{name: "between, before and after",
			before: entry("Banana", "香蕉") + "\n" + entry("Orange", "橙子") + "\n" + entry("Zebra", "我的斑马") + "\n" + entry("Zoo", "动物园"),
			want: entry("Apple", "苹果") + "\n" + entry("Banana", "香蕉") + "\n" + entry("Mango", "芒果") + "\n" + entry("Orange", "橙子") + "\n" +
				entry("Zebra", "我的斑马") + "\n" + entry("Zoo", "动物园") + "\n" + entry("apple", "小写的苹果")},
		{name: "comments and spacing are kept",
			before: "# 手写的说明\n\n# 香蕉的注释\n" + entry("Banana", "香蕉") + "\n\n" + entry("Zebra", "斑马") + "# 末尾的注释",
			want: "# 手写的说明\n\n" + entry("Apple", "苹果") + "\n# 香蕉的注释\n" + entry("Banana", "香蕉") + "\n\n" + entry("Mango", "芒果") + "\n" +
				entry("Zebra", "斑马") + "# 末尾的注释\n\n" + entry("apple", "小写的苹果")},
		{name: "short form and other quoting",
			before: "\"Apple\" = \"简写\"\n\n['Mango']\nother = \"单引号\"\n\n[Zebra]\nother = \"不加引号\"\n",
			want:   "\"Apple\" = \"简写\"\n\n['Mango']\nother = \"单引号\"\n\n[Zebra]\nother = \"不加引号\"\n\n" + entry("apple", "小写的苹果")},
		{name: "CRLF",
			before: "[\"Banana\"]\r\nother = \"香蕉\"\r\n",
			want:   "[\"Apple\"]\r\nother = \"苹果\"\r\n\r\n[\"Banana\"]\r\nother = \"香蕉\"\r\n\r\n[\"Mango\"]\r\nother = \"芒果\"\r\n\r\n[\"Zebra\"]\r\nother = \"斑马\"\r\n\r\n[\"apple\"]\r\nother = \"小写的苹果\"\r\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := addTranslations([]byte(tt.before), []byte(sample))
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(got))
		})
	}

	_, err := addTranslations([]byte("[\"Apple\"\nother = 1\n"), []byte(sample))
	assert.Error(t, err, "a file that does not parse is not changed")
}
