package templates

import (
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

// layerShared 是各层里不按名字分的文件：data.go 放各仓储共用的 Data，event.go 放发消息、处理消息的选项和方法。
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
				for _, layer := range []string{"entry", "service", "biz", "data"} {
					dir := path.Join(ModuleRoot, m.Name(), layer)
					files, err := fs.ReadDir(project, dir)
					if layer != "entry" && err != nil {
						continue // 不是每个模块都有 biz、data（如只发消息的模块）
					}
					require.NoError(t, err, "every module has an entry package")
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
		if slices.Contains(layerShared[layer], name) {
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

// checkDatabaseCalls 检查模块的事务由 service 开启，只有 data 取数据库句柄。
func checkDatabaseCalls(t *testing.T, filename, layer string, src []byte) {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, filename, src, parser.SkipObjectResolution)
	require.NoError(t, err)
	ast.Inspect(f, func(n ast.Node) bool {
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
		}
		return true
	})
}
