package templates

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entryFile 是 entry 包里允许的文件名：doc.go，以及每种调用方一个文件（http.go、cmd.go、consumer.go），
// 模块里有几个资源时前面加资源名（如 order_item_http.go），测试是同名的 _test.go。
var entryFile = regexp.MustCompile(`^(doc|([a-z][a-z0-9_]*_)?(http|cmd|consumer))(_test)?\.go$`)

// layerFile 是 biz、data、service 里按名字放代码的文件：<名字>.go 放名字是 <名字> 的用例、仓储或服务，
// 如 order_item.go 放 OrderItemUsecase；值返回这个文件里必须有的声明。
var layerFile = map[string]func(camel string) string{
	"biz":     func(camel string) string { return "\ntype " + camel + "Usecase struct" },
	"data":    func(camel string) string { return "\nfunc New" + camel + "Repo(" },
	"service": func(camel string) string { return "\ntype " + camel + "Service struct" },
}

// layerShared 是各层里不按名字分的文件：data.go 放各仓储共用的辅助函数，event.go 放发消息、处理消息的选项和方法。
var layerShared = map[string][]string{
	"data":    {"data.go"},
	"service": {"event.go"},
}

// flatModules 是不分层的模块：<目录>/<模块> → 模块目录里允许的 Go 文件。它们不值得分 entry、service、biz、data，
// module.go（模块的定义和包文档）和别的文件直接放在模块目录里。现在只有 profile hello 的 hello 模块，它只有一个处理器。
var flatModules = map[string][]string{
	ProfilesDir + "/hello/hello": {"module.go", "handler.go", "handler_test.go"},
}

// TestModuleLayout 检查模块样板和每个 profile 的每个模块的 entry、service、biz、data 包用同样的文件组织，
// 见仓库 AGENTS.md 的“profile 和模块样板”：
//   - 包文档只写在 doc.go；
//   - entry 每种调用方一个文件；
//   - biz、data、service 按用例、仓储、服务的名字分文件，如 OrderItemService 在 service/order_item.go。
//
// empty 没有模块；flatModules 里的模块不分层，只检查它没有这几层、Go 文件就是列出的那些。
func TestModuleLayout(t *testing.T) {
	sources := map[string]fs.FS{ModuleDir: Module()}
	for _, name := range Profiles() {
		sources[ProfilesDir+"/"+name] = Profile(name)
	}
	seen := map[string]bool{} // flatModules 里确实有的模块，名单不留过时的条目
	for _, src := range slices.Sorted(maps.Keys(sources)) {
		project := sources[src]
		modules, err := fs.ReadDir(project, ModuleRoot)
		if src == ProfilesDir+"/empty" {
			require.ErrorIs(t, err, fs.ErrNotExist, "the empty profile has no modules")
			continue
		}
		require.NoError(t, err)
		require.NotEmpty(t, modules)
		for _, m := range modules {
			if !m.IsDir() {
				continue
			}
			t.Run(src+"/"+m.Name(), func(t *testing.T) {
				if want, ok := flatModules[src+"/"+m.Name()]; ok {
					seen[src+"/"+m.Name()] = true
					checkFlat(t, project, path.Join(ModuleRoot, m.Name()), want)
					return
				}
				// 对外提供的库存操作、事件和钩子也不能传递数据库句柄。
				for _, pkg := range []string{"stock", "event"} {
					files, err := fs.Glob(project, path.Join(ModuleRoot, m.Name(), pkg, "*.go"))
					require.NoError(t, err)
					for _, file := range files {
						if strings.HasSuffix(file, "_test.go") {
							continue
						}
						b, err := fs.ReadFile(project, file)
						require.NoError(t, err)
						checkDatabaseCalls(t, file, pkg, b)
					}
				}
				for _, layer := range []string{"entry", "service", "biz", "data"} {
					dir := path.Join(ModuleRoot, m.Name(), layer)
					files, err := fs.ReadDir(project, dir)
					if (layer == "biz" || layer == "data") && errors.Is(err, fs.ErrNotExist) {
						continue // 不是每个模块都有 biz、data（如只发消息的模块）
					}
					require.NoError(t, err, "read module layer %s", layer)
					checkLayer(t, project, dir, layer, files)
				}
			})
		}
	}
	for name := range flatModules {
		assert.True(t, seen[name], "flatModules lists %s, which no longer exists", name)
	}
}

// checkFlat 检查不分层的模块 dir：没有 entry、service、biz、data 这几层，Go 文件就是 want 列出的那些。
func checkFlat(t *testing.T, project fs.FS, dir string, want []string) {
	t.Helper()
	entries, err := fs.ReadDir(project, dir)
	require.NoError(t, err)
	var files []string
	for _, e := range entries {
		if e.IsDir() {
			assert.NotContains(t, []string{"entry", "service", "biz", "data"}, e.Name(), "%s is a flat module: it has no layers", dir)
			continue
		}
		if strings.HasSuffix(e.Name(), ".go") {
			files = append(files, e.Name())
		}
	}
	assert.ElementsMatch(t, want, files, "%s: the Go files of a flat module", dir)
}

// checkLayer 检查模块的一层 dir 里的文件 files，见 TestModuleLayout。
func checkLayer(t *testing.T, project fs.FS, dir, layer string, files []fs.DirEntry) {
	t.Helper()
	var hasDoc bool
	for _, f := range files {
		name := f.Name()
		if f.IsDir() || !strings.HasSuffix(name, ".go") {
			continue // 子包（如 biz/biztest）是测试替身，不检查
		}
		b, err := fs.ReadFile(project, path.Join(dir, name))
		require.NoError(t, err)
		text := string(b)
		pkgDoc := strings.HasPrefix(text, "// Package ") || strings.Contains(text, "\n// Package ")
		assert.Equal(t, name == "doc.go", pkgDoc, "%s/%s: the package doc is in doc.go and only there", dir, name)
		hasDoc = hasDoc || name == "doc.go"
		if name == "doc.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		checkDatabaseCalls(t, path.Join(dir, name), layer, b)
		if layer == "entry" {
			assert.Regexp(t, entryFile, name, "%s: one file per kind of caller: http.go, cmd.go, consumer.go", dir)
			continue
		}
		// book/stock 的对外函数由 book/data 实现，没有单独的用例或仓储构造函数。
		if slices.Contains(layerShared[layer], name) || (dir == "internal/module/book/data" && name == "stock.go") {
			continue
		}
		want := layerFile[layer](camel(strings.TrimSuffix(name, ".go")))
		assert.Contains(t, text, want, "%s/%s: a file is named after the usecase, repo or service in it", dir, name)
	}
	assert.True(t, hasDoc, "%s has doc.go", dir)
}

// camel 把蛇形的 order_item 转成 OrderItem。
func camel(snake string) string {
	var b strings.Builder
	for word := range strings.SplitSeq(snake, "_") {
		if word != "" {
			b.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return b.String()
}

// checkDatabaseCalls 检查生产代码的依赖方向、事务入口、取库位置、查询条件的写法和消息方法的归属。
func checkDatabaseCalls(t *testing.T, filename, layer string, src []byte) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	require.NoError(t, err)
	for _, imp := range f.Imports {
		p := strings.Trim(imp.Path.Value, `"`)
		switch {
		case strings.HasPrefix(p, "gorm.io/"), strings.HasSuffix(p, "/mcache"):
			assert.Equal(t, "data", layer, "%s: only data imports %s", filename, p)
		case strings.Contains(p, "/internal/module/"):
			switch path.Base(p) {
			case "data":
				assert.Equal(t, "stock", layer, "%s: %s cannot import %s", filename, layer, p)
			case "entry", "service":
				assert.Equal(t, "entry", layer, "%s imports %s", filename, p)
			}
		case strings.HasSuffix(p, "/infra/idb"), strings.HasSuffix(p, "/mdb"):
			assert.NotEqual(t, "biz", layer, "%s imports %s", filename, p)
		case p == "net/http", p == "github.com/go-chi/chi/v5", p == "github.com/spf13/cobra", strings.HasSuffix(p, "/mhttpx"):
			assert.Equal(t, "entry", layer, "%s imports %s", filename, p)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		if decl, ok := n.(*ast.FuncDecl); ok && layer == "service" && !strings.Contains(filename, "/bookimport/") && !strings.Contains(filename, "/bot/") {
			if strings.HasPrefix(decl.Name.Name, "Handle") || decl.Name.Name == "FlushOutbox" || decl.Name.Name == "publishCreated" {
				assert.Equal(t, "event.go", path.Base(filename), "%s: message methods belong in event.go", filename)
			}
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		switch sel.Sel.Name {
		case "Transaction", "Begin", "BeginTx", "Commit", "Rollback":
			assert.Equal(t, "service", layer, "%s: only service manages transactions", fset.Position(sel.Pos()))
		case "DB":
			assert.Equal(t, "data", layer, "%s: only data obtains a database handle", fset.Position(sel.Pos()))
		case "First", "Last", "Take", "Find", "Delete":
			// gorm 把这些方法第一个参数后面的内联条件里不是纯数字的字符串当作 SQL：把 ID 的类型改成字符串之后，
			// First(&rec, id) 就能被请求里的 ID 注入。收 ctx 的是别的方法，如缓存的 Delete(ctx, key)
			if len(call.Args) < 2 {
				break
			}
			if dest, ok := call.Args[0].(*ast.UnaryExpr); ok && dest.Op == token.AND {
				assert.Fail(t, "inline condition", "%s: pass conditions to Where, not to %s", fset.Position(sel.Pos()), sel.Sel.Name)
			}
		}
		return true
	})
}
