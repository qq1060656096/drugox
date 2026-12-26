package cli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/token"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
	"github.com/spf13/cobra"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/templates"
)

// 这个文件是 drugox module resource add：给已有的模块加一个资源（一张表的增删改查）。planResource 算出要新建的文件和
// 要补的译文，不动项目。代码来自模块样板 product，和 module new <资源> 生成的一样，只是放进已有的模块：文件名带上资源名，
// 和模块已有的代码会重名的名字带上资源名（resourceRenamed），和业务无关的工具模块有就用它的（resourceShared）。
// 把资源接进 module.go 的代码在 module_resource_register.go，runResourceAdd 把两边合在一起、写文件、打印结果。

var (
	// errResourceExists 表示资源、它的表或者它要用的名字已经有了。
	errResourceExists = errors.New("resource already exists")
	// errResourceMismatch 表示模块不是这个命令能接着加资源的样子。
	errResourceMismatch = errors.New("cannot add the resource")
)

// resourceDoc 是生成的项目里讲怎么手工给模块加资源的说明，这个命令做不了时让人照着做。
const resourceDoc = "docs/agent/module-resource.md"

// resourceAddOptions 是 drugox module resource add 的参数。
type resourceAddOptions struct {
	Module   string // 模块名，如 order
	Resource string // 资源名，如 order_item
	Plural   string // --plural：资源名的复数，为空时按英语规则生成
	DryRun   bool   // --dry-run：什么都不改，打印会做的事
	NoHTTP   bool   // 应用没有 serve，不生成 HTTP 接口：不是参数，按 cmd/app/main.go 的 BuiltinCommands
}

// names 返回模块和资源的名字，没给复数时按 plural 的规则生成。
func (o resourceAddOptions) names() resourceNames {
	return resourceNames{module: o.Module, forms: forms{singular: o.Resource, plural: cmp.Or(o.Plural, plural(o.Resource))}}
}

// check 检查参数：模块名、资源名和复数都按模块名的规则（资源名也是命令名，不能是保留的名字），资源名不能和模块名相同。
// 资源的代码放在以它命名的文件里，名字还要过 checkGoFileName。
func (o *resourceAddOptions) check(ctx context.Context) error {
	for _, name := range []string{o.Module, o.Resource, o.names().plural} {
		if err := checkModuleName(ctx, name); err != nil {
			return err
		}
	}
	if err := checkGoFileName(ctx, o.Resource); err != nil {
		return err
	}
	if o.Resource == o.Module {
		return errors.New(mlang.T(ctx, "the resource cannot have the same name as the module ({{.Name}}); name it after the new table, e.g. {{.Name}}_item",
			map[string]any{"Name": o.Module}))
	}
	return nil
}

// moduleResourceCommand 返回 module resource 命令，下面挂 add 子命令，version 是 drugox 自己的版本。不带子命令时打印帮助。
func moduleResourceCommand(ctx context.Context, version string) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "resource",
		Short: mlang.T(ctx, "Manage the resources of a module"),
		Args:  clilang.NoArgs(ctx),
		RunE: func(cmd *cobra.Command, _ []string) error {
			return cmd.Help()
		},
	}
	cmd.AddCommand(resourceAddCommand(ctx, version))
	return cmd
}

// resourceAddCommand 返回 module resource add 命令，version 是 drugox 自己的版本。
func resourceAddCommand(ctx context.Context, version string) *cobra.Command {
	var opts resourceAddOptions
	cmd := &cobra.Command{
		Use:   "add " + mlang.T(ctx, "<module>") + " " + mlang.T(ctx, "<resource>"),
		Short: mlang.T(ctx, "Add a table with create, read, update and delete to an existing module"),
		Long: mlang.T(ctx, `Run it in the project root as drugox module resource add <module> <resource>, e.g.
drugox module resource add order order_item. A resource is one table with its create, read, update, delete
and pagination: the code that drugox module new <resource> generates, put into a module that is already
there. drugox has to be the version the project depends on.

It adds to internal/module/<module>:

  biz/<resource>.go, data/<resource>.go, service/<resource>.go
                              the business rules, the repository and the service of the resource
  biz/biztest/<resource>.go   the in-memory repository that the tests use
  entry/<resource>_http.go    the routes /<plural>
  entry/<resource>_cmd.go     the commands <resource> create, get and list
  tests for each of them
  translations/zh-CN.toml     the entries that the file does not have yet
  module.go                   four places: the service variable, its creation in Boot, the routes in Routes
                              and the command in the list that Commands returns

and the migration that creates the table, after the migrations of the module in their group of migrations/
(default when the module has none yet).

It only adds: the code, comments and migrations that exist stay as they are. When a file or a name of the new
resource is already there, nothing is changed. A name that the module may already use carries the resource
name, e.g. ErrOrderItemNotFound, OrderItemHTTP and OrderItemCommand; helpers that have nothing to do with the
resource, such as parseID and printJSON, are not added again when the module has them. When module.go does
not have the usual form, the files are still created and the lines to add to it are printed instead.

It does not add to a module that keeps its data by tenant (the modules of the profile tenant-db, goods,
account, apps, roles and employees of the profile saas) or to one that has no table of its own (one generated with
module new --consume): the error says what to do instead.

The names may only use lowercase letters, digits and underscores. The resource cannot have the name of the
module or of another module: its commands are <resource> create, get and list, next to those of the modules.
Like module new, it refuses a name that Go would read as a test file or a platform (ab_test, app_ios) and a
table that would be a reserved word in the project's database.
--plural gives the plural of the resource, used in the table name and the routes. When the app has no serve
command (BuiltinCommands in cmd/app/main.go), no HTTP interface is generated. With --dry-run nothing is
changed: it prints the files it would create and change.

A resource that has little to do with the module is simpler to keep in a module of its own: use
drugox module new for it.`),
		Example: `  drugox module resource add order order_item
  drugox module resource add staff person --plural people
  drugox module resource add order order_item --dry-run`,
		Args: clilang.ExactArgs(ctx, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts.Module, opts.Resource = args[0], args[1]
			root, err := os.Getwd()
			if err != nil {
				return err
			}
			return runResourceAdd(cmd.Context(), cmd.OutOrStdout(), root, opts, version, time.Now())
		},
	}
	f := cmd.Flags()
	f.StringVar(&opts.Plural, "plural", "", mlang.T(ctx, "plural of the resource, used in the table name and the routes (generated by English rules by default, e.g. category → categories)"))
	f.BoolVar(&opts.DryRun, "dry-run", false, mlang.T(ctx, "change nothing: print the files that would be created and changed"))
	return cmd
}

// runResourceAdd 给项目根目录 root 里已有的模块加一个资源，做了什么和下一步写到 out。迁移的序号接在模块的迁移后面，
// 日期是 now 的日期。version 是本命令的版本，和项目依赖的 drugox 不同时拒绝。项目没有数据库时返回包装 errNoDatabase 的错误。
// 改动在动文件之前全部算好，中途写失败时撤销已经写的；module.go 不是能自动加的写法时别的照样做，要加的代码打印出来。
func runResourceAdd(ctx context.Context, out io.Writer, root string, opts resourceAddOptions, version string, now time.Time) error {
	if err := opts.check(ctx); err != nil {
		return err
	}
	mod, s, err := readProject(ctx, root)
	if err != nil {
		return err
	}
	// 没有数据库的项目先拒绝：它的 go.mod 里没有 drugox 的 tool 指令，下面让人改用 go tool drugox 的提示帮不上忙
	if !s.hasDB() {
		return clilang.WrapError(mlang.T(ctx, "this project has no database ({{.File}} says db: none), and a resource is a table with its code, so none can be added; to have resources, generate a project with drugox new --profile empty or another profile that has a database",
			map[string]any{"File": projectFile}), errNoDatabase)
	}
	if mod.drugox != "" && !mod.replaced && isRelease(version) && version != mod.drugox {
		return clilang.WrapError(mlang.T(ctx, "this project depends on drugox {{.Project}}, but this command is drugox {{.Version}}; run go tool drugox module resource add {{.Name}} {{.Resource}} in the project to use the project's version",
			map[string]any{"Project": mod.drugox, "Version": version, "Name": opts.Module, "Resource": opts.Resource}), errVersionMismatch)
	}
	commands, filtered := projectCommands(root)
	opts.NoHTTP = filtered && !slices.Contains(commands, "serve")
	if err := recoverPending(ctx, out, root, opts.DryRun); err != nil {
		return err
	}
	p, err := planResource(ctx, root, mod.path, s, opts, now)
	if err != nil {
		return err
	}
	if err := p.planRegistration(root, mod.path); err != nil {
		return err
	}
	if !opts.DryRun {
		if err := p.files.applyOrUndo(root); err != nil {
			return err
		}
	}
	printResourceAdd(ctx, out, p, opts)
	return nil
}

// resourcePlan 是一次 module resource add 要做的全部改动，在改动项目之前算好。
type resourcePlan struct {
	files       addPlan       // 要新建和修改的文件
	names       resourceNames // 模块和资源的名字
	dir         string        // 模块目录，相对项目根目录
	moduleFile  string        // 模块的 module.go，相对项目根目录
	migrations  []string      // files 里新建的迁移文件
	http        bool          // 生成了 HTTP 接口
	registered  bool          // files 里有把资源接进 module.go 的修改，见 planRegistration
	registerErr error         // 没法自动接进 module.go 的原因，要手工加
	register    []string      // 接进 module.go 要加的代码和各自加在哪（resourceRegistration.lines），没能自动加时让人照着加
}

// addFile 记下要新建的文件 rel，内容是 data。
func (p *resourcePlan) addFile(rel string, data []byte) {
	p.files.created = append(p.files.created, rel)
	p.files.content[rel] = data
	p.files.perm[rel] = 0o644
}

// resourcePackages 是模块样板里放着新资源的代码的包，相对模块目录；新文件按这个顺序记进计划。
var resourcePackages = []string{"biz", "biz/biztest", "data", "service", "entry"}

// resourceFile 是样板模块里新资源要的一个文件，路径都相对模块目录。
type resourceFile struct {
	sample string // 在样板模块里
	target string // 在目标模块里
}

// resourceFiles 返回资源 resource 要的样板文件和它们在目标模块里的名字。样板别的文件不要：data/data.go 是模块共用的，
// 目标模块已经有；module.go 另外接线；消费者和事件（entry/consumer*.go、service/event*.go）新资源不带；
// 各层的 doc.go 只在目标的那个目录还没有 Go 文件时加，见 planCode。
func resourceFiles(resource string) []resourceFile {
	sample := templates.SampleModule
	return []resourceFile{
		{"biz/" + sample + ".go", "biz/" + resource + ".go"},
		{"biz/" + sample + "_test.go", "biz/" + resource + "_test.go"},
		{"biz/biztest/repo.go", "biz/biztest/" + resource + ".go"},
		{"biz/biztest/repo_test.go", "biz/biztest/" + resource + "_test.go"},
		{"data/" + sample + ".go", "data/" + resource + ".go"},
		{"data/" + sample + "_test.go", "data/" + resource + "_test.go"},
		{"service/" + sample + ".go", "service/" + resource + ".go"},
		{"service/" + sample + "_test.go", "service/" + resource + "_test.go"},
		{"service/imports_test.go", "service/imports_test.go"},
		{"entry/http.go", "entry/" + resource + "_http.go"},
		{"entry/http_test.go", "entry/" + resource + "_http_test.go"},
		{"entry/cmd.go", "entry/" + resource + "_cmd.go"},
		{"entry/cmd_test.go", "entry/" + resource + "_cmd_test.go"},
	}
}

// resourceRenamed 是样板里不带资源名的包级名字：包（相对模块目录）→ 样板里的名字 → 新资源里的名字。一个模块只有一个资源时
// 它们不会重名，放进已有的模块就要带上资源名。新名字用样板的资源名 product 写，生成时随词形换成新资源的：
// ErrProductNotFound → ErrOrderItemNotFound。同一个包的源码和测试用一张表。
// 样板加了、改了这样的名字时这里跟着改，TestResourceNames 检查样板的每个包级名字都有着落。
var resourceRenamed = map[string]map[string]string{
	"biz": {
		"ErrNotFound":    "ErrProductNotFound",
		"StatusActive":   "ProductStatusActive",
		"StatusInactive": "ProductStatusInactive",
		"defaultPage":    "defaultProductPage",
		"defaultSize":    "defaultProductSize",
		// 测试
		"recordRepo":                   "productRecordRepo",
		"TestUsecaseDefaultStatus":     "TestProductUsecaseDefaultStatus",
		"TestUsecaseReturnsRepoErrors": "TestProductUsecaseReturnsRepoErrors",
	},
	"biz/biztest": {
		"Repo":              "ProductRepo",
		"NewRepo":           "NewProductRepo",
		"TestRepoLifecycle": "TestProductRepoLifecycle",
		"TestRepoFailures":  "TestProductRepoFailures",
	},
	"data": {
		"record":   "productRecord",
		"toRecord": "toProductRecord",
		"find":     "findProduct",
		"TestRepo": "TestProductRepo",
	},
	"service": {
		// 测试
		"newService":        "newProductService",
		"TestStorageErrors": "TestProductStorageErrors",
	},
	"entry": {
		"HTTP":          "ProductHTTP",
		"NewHTTP":       "NewProductHTTP",
		"httpError":     "productHTTPError",
		"Command":       "ProductCommand",
		"createCommand": "createProductCommand",
		"getCommand":    "getProductCommand",
		"listCommand":   "listProductCommand",
		"cmdError":      "productCmdError",
		// 测试
		"TestHTTP":             "TestProductHTTP",
		"TestHTTPStorageError": "TestProductHTTPStorageError",
		"newTestRouter":        "newProductTestRouter",
		"TestCommand":          "TestProductCommand",
		"runCommand":           "runProductCommand",
		"seed":                 "productSeed",
	},
}

// resourceNoProse 是 resourceRenamed 里和普通的词分不开的名字：注释的正文里不替换，只改代码和文档注释开头的那一处。
var resourceNoProse = []string{"HTTP", "Command", "Repo", "record", "find", "seed"}

// resourceShared 是样板里和业务无关的共用工具：包（相对模块目录）→ 名字。目标模块有就用它的，新文件里那份删掉；
// 没有就留在样板声明它的那个文件对应的新文件里，名字不变。目标模块的那份要和样板的参数、返回类型一样，见 declShape。
// data 的三个在样板的 data/data.go 里，新资源不带这个文件，目标模块必须已经有。
// TestNoTransportImports 检查的是整个 service 包，模块有一个就够：样板的 service/imports_test.go 里只有它，
// 目标模块有它时这个文件删空了，就不加。
var resourceShared = map[string][]string{
	"data":        {"Data", "NewData", "now"},
	"entry":       {"parseID", "queryInt", "printJSON", "decode", "serve", "zhContext"},
	"biz":         {"fieldErrors"},
	"biz/biztest": {"ErrStorage"},
	"service":     {"TestNoTransportImports"},
}

// resourceFeatures 返回新资源打开的样板功能：表和增删改查，应用有 serve 时加上 HTTP 接口。队列、任务都不开。
func resourceFeatures(noHTTP bool) featureSet {
	if noHTTP {
		return newFeatureSet(templates.FeatureCRUD)
	}
	return newFeatureSet(templates.FeatureCRUD, templates.FeatureHTTP)
}

// planResource 算出给项目 root（module 路径 modulePath、能力 s）的模块 opts.Module 加资源 opts.Resource 要做的改动，
// 不动项目，也不碰模块的 module.go。迁移的序号接在模块的迁移所在分组的后面，日期是 now 的日期。
//
// 参数不合法时返回说明原因的错误；模块不存在时返回包装 errModuleNotFound 的错误；资源、它的表或者要用的名字已经有了时
// 返回包装 errResourceExists 的错误；模块不是能接着加的样子（没有自己的表、分租户、共用工具和样板的不一样、
// 没有翻译文件、迁移分在几个分组）时返回包装 errResourceMismatch 的错误。
func planResource(ctx context.Context, root, modulePath string, s stack, opts resourceAddOptions, now time.Time) (*resourcePlan, error) {
	if err := opts.check(ctx); err != nil {
		return nil, err
	}
	n := opts.names()
	p := &resourcePlan{
		files: addPlan{content: map[string][]byte{}, perm: map[string]fs.FileMode{}},
		names: n,
		dir:   path.Join(templates.ModuleRoot, n.module),
		http:  !opts.NoHTTP,
	}
	p.moduleFile = path.Join(p.dir, "module.go")
	if err := checkTableName(ctx, s.DB, n.plural); err != nil {
		return nil, err
	}
	// 以资源名命名的文件换名后不能和固定名字的文件撞上，如资源 imports 的测试和 imports_test.go
	targets := map[string]bool{}
	for _, rf := range resourceFiles(n.singular) {
		if targets[rf.target] {
			return nil, errDuplicateFile(ctx, n.singular, path.Join(p.dir, rf.target))
		}
		targets[rf.target] = true
	}
	if err := checkModuleFile(ctx, root, p.moduleFile, n.module); err != nil {
		return nil, err
	}
	// 资源的命令是并列的 <资源> create，和叫这个名字的模块的命令重名
	other := path.Join(templates.ModuleRoot, n.singular)
	if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(other))); err == nil {
		return nil, clilang.WrapError(mlang.T(ctx, "module {{.Resource}} already exists ({{.Dir}}): its commands would have the same name as those of the new resource; choose another resource name",
			map[string]any{"Resource": n.singular, "Dir": other}), errResourceExists)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	// 渲染样板。替换对的顺序要紧：样板模块的导入路径先换成目标模块的（子包的导入指向 order，不是 order_item），
	// 再是样板别的导入路径，最后才是词形
	sample := templates.SampleModule
	importPath := modulePath + "/" + p.dir
	words := forms{singular: sample, plural: plural(sample)}.pairs(n.forms)
	mk := fileMaker{
		src: templates.Module(),
		r: strings.NewReplacer(append([]string{
			templates.ModuleImportPath + "/" + path.Join(templates.ModuleRoot, sample), importPath,
			templates.ModuleImportPath, modulePath,
		}, words...)...),
		tags:     s.tags(),
		features: resourceFeatures(opts.NoHTTP),
	}
	rendered, err := renderResourceSample(mk)
	if err != nil {
		return nil, err
	}
	if err := fixResourceWording(rendered, n); err != nil {
		return nil, err
	}
	samplePkgs, err := parseSamplePackages(rendered)
	if err != nil {
		return nil, err
	}

	target, err := readResourceModule(root, p.dir)
	if err != nil {
		return nil, err
	}
	have, err := target.check(ctx, n, samplePkgs)
	if err != nil {
		return nil, err
	}
	edits, err := planResourceTranslations(ctx, root, p.dir, n, rendered)
	if err != nil {
		return nil, err
	}
	if err := p.planCode(ctx, root, importPath, target, rendered, have, strings.NewReplacer(words...)); err != nil {
		return nil, err
	}
	// 样板里不带样板名的包级名字换名后可能撞上带样板名的
	if err := checkDuplicateDecls(ctx, n.singular, p.files.content); err != nil {
		return nil, err
	}
	if err := p.planMigrations(ctx, root, s, mk, now); err != nil {
		return nil, err
	}
	p.files.edits = edits
	return p, nil
}

// renderResourceSample 用 mk 渲染样板模块，返回渲染出的全部文件：路径（相对样板模块目录，如 biz/product.go）→ 内容。
// 功能没打开的文件不在里面；新资源不要的（module.go、data/data.go 等）也在，由调用方挑。
func renderResourceSample(mk fileMaker) (map[string][]byte, error) {
	dir := path.Join(templates.ModuleRoot, templates.SampleModule)
	files := map[string][]byte{}
	err := fs.WalkDir(mk.src, dir, func(name string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
			return err
		case d.IsDir() && d.Name() == templates.MetaDir:
			return fs.SkipDir
		case d.IsDir():
			return nil
		}
		_, data, skip, err := mk.make(name)
		if err != nil || skip {
			return err
		}
		files[strings.TrimPrefix(name, dir+"/")] = data
		return nil
	})
	return files, err
}

// fixResourceWording 改掉渲染好的样板 files（见 renderResourceSample）里放进已有的模块之后不准的注释：样板的模块只有一个
// 资源，模块名就是资源名，注释里说“模块”的地方换完词形说的成了资源 n.singular，这里改回说模块 n.module 或者改成说资源。
// 迁移开头的那一句在 planMigrations 里改。样板的原文找不到时返回错误：样板改了这几句，这里要跟着改。
func fixResourceWording(files map[string][]byte, n resourceNames) error {
	for _, fix := range []struct{ file, old, new string }{
		// 迁移文件名里的模块段是目标模块，不是资源
		{"data/" + templates.SampleModule + ".go", "模块是 " + n.singular + " 的迁移", "模块是 " + n.module + " 的迁移"},
		// 命令是并列的 <资源> create，模块的名字不在里面
		{"entry/cmd.go", "命令名是模块名", "命令名是资源名"},
	} {
		text, err := replaceOnce(string(files[fix.file]), fix.old, fix.new)
		if err != nil {
			return fmt.Errorf("%s: %w", fix.file, err)
		}
		files[fix.file] = []byte(text)
	}
	return nil
}

// parseSamplePackages 解析渲染好的样板 files（见 renderResourceSample）里的 Go 文件，按包分开：包（相对模块目录）→ 文件，
// 按文件名排序。
func parseSamplePackages(files map[string][]byte) (map[string][]*goFile, error) {
	pkgs := map[string][]*goFile{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if path.Ext(name) != ".go" {
			continue
		}
		f, err := parseGoFile(name, files[name])
		if err != nil {
			return nil, err
		}
		pkgs[path.Dir(name)] = append(pkgs[path.Dir(name)], f)
	}
	return pkgs, nil
}

// resourcePackage 是目标模块的一个包里已有的代码。
type resourcePackage struct {
	dir   string    // 包的目录，相对项目根目录
	name  string    // 包名，和样板里这个包的一样
	files []*goFile // 目录里的源码
	tests []*goFile // 目录里的测试文件
}

// empty 报告包的目录里是不是还没有 Go 文件。
func (p *resourcePackage) empty() bool { return len(p.files)+len(p.tests) == 0 }

// find 返回包里声明 name（写法见 declNames）的文件和声明，没有时都是 nil。tests 为 false 时只找源码：
// 源码用不到测试文件里的声明。包名不是 p.name 的文件不算（如 entry_test 包的测试），新文件用不到它们的名字，也不会和它们重名。
func (p *resourcePackage) find(name string, tests bool) (*goFile, ast.Decl) {
	own := func(files []*goFile) []*goFile {
		return slices.DeleteFunc(slices.Clone(files), func(f *goFile) bool { return f.ast.Name.Name != p.name })
	}
	if f, d := findDecl(own(p.files), name); f != nil || !tests {
		return f, d
	}
	return findDecl(own(p.tests), name)
}

// resourceModule 是目标模块里已有的代码：包（相对模块目录，见 resourcePackages）→ 这个包。
type resourceModule map[string]*resourcePackage

// readResourceModule 读出项目 root 里目录 dir 下的模块。
func readResourceModule(root, dir string) (resourceModule, error) {
	m := resourceModule{}
	for _, pkg := range resourcePackages {
		rp := &resourcePackage{dir: path.Join(dir, pkg), name: path.Base(pkg)}
		var err error
		if rp.files, rp.tests, err = readGoDir(root, rp.dir); err != nil {
			return nil, err
		}
		m[pkg] = rp
	}
	return m, nil
}

// check 检查模块 m 是能接着加资源 n 的样子：有 biz、data 两个包，data 里有不分租户的 Data、NewData 和 now，
// 模块已有的共用工具（resourceShared）和样板 sample（见 parseSamplePackages）里的参数、返回类型一样。
// 不是时返回包装 errResourceMismatch 的错误。返回模块已有的共用工具：包 → 名字。
func (m resourceModule) check(ctx context.Context, n resourceNames, sample map[string][]*goFile) (map[string][]string, error) {
	mismatch := func(msg string) error { return clilang.WrapError(msg, errResourceMismatch) }
	vars := map[string]any{"Name": n.module, "Resource": n.singular, "Doc": resourceDoc}

	// 没有 biz、data 的模块没有自己的表，如 module new --consume 生成的：没有可以照着接的地方
	for _, pkg := range []string{"biz", "data"} {
		rp := m[pkg]
		if !slices.ContainsFunc(rp.files, func(f *goFile) bool { return f.ast.Name.Name == rp.name }) {
			vars["Dir"] = rp.dir
			return nil, mismatch(mlang.T(ctx, "module {{.Name}} has no table of its own: there is no Go code in {{.Dir}}; to add a table, generate a module with drugox module new {{.Resource}}", vars))
		}
	}
	// 分租户的模块：data 包声明了 Tenancy，或者 Data 里放的不是 *gorm.DB（tenant-db、saas 的是按租户选库的 idb）。
	// 先看 Tenancy：分租户的模块 data 包的写法本来就和样板不一样，说它“不是 module new 的写法”没说到点上
	data := m["data"]
	byTenant := func(f *goFile) error {
		vars["File"] = f.name
		return mismatch(mlang.T(ctx, "module {{.Name}} keeps its data by tenant (see {{.File}}), and this command only adds resources that are not split by tenant; add the resource by hand, see {{.Doc}} in the project", vars))
	}
	if tenancy, _ := data.find("Tenancy", false); tenancy != nil {
		return nil, byTenant(tenancy)
	}
	for _, name := range resourceShared["data"] {
		if f, _ := data.find(name, false); f == nil {
			vars["Dir"], vars["Decl"] = data.dir, name
			return nil, mismatch(mlang.T(ctx, "module {{.Name}} is not laid out as drugox module new generates modules: {{.Dir}} does not declare {{.Decl}}, which the code of the new resource uses; to add a table, generate a module with drugox module new {{.Resource}}", vars))
		}
	}
	if dataFile, dataDecl := data.find("Data", false); !holdsGormDB(dataFile, dataDecl) {
		return nil, byTenant(dataFile)
	}

	have := map[string][]string{}
	for _, pkg := range resourcePackages {
		for _, name := range resourceShared[pkg] {
			sf, sd := findDecl(sample[pkg], name)
			if sf == nil {
				continue // 这次没渲染出来，如没有 HTTP 接口时的 parseID
			}
			// 样板在测试里声明的，目标模块放在源码里也用得到；反过来不行
			tf, td := m[pkg].find(name, strings.HasSuffix(sf.name, "_test.go"))
			if tf == nil {
				continue
			}
			if got, want := declShape(tf, td), declShape(sf, sd); got != want {
				vars["File"], vars["Decl"], vars["Have"], vars["Want"] = tf.name, name, got, want
				return nil, mismatch(mlang.T(ctx, "{{.File}} declares {{.Decl}} as {{.Have}}, but the code of the new resource uses it as {{.Want}}; add the resource by hand, see {{.Doc}} in the project", vars))
			}
			have[pkg] = append(have[pkg], name)
		}
	}
	return have, nil
}

// holdsGormDB 报告声明 d（在文件 f 里）里的结构体 Data 是不是有字段 db *gorm.DB，也就是样板那样不分租户的 Data。
func holdsGormDB(f *goFile, d ast.Decl) bool {
	g, ok := d.(*ast.GenDecl)
	if !ok {
		return false
	}
	for _, spec := range g.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Data" {
			continue
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return false
		}
		for _, field := range st.Fields.List {
			if !slices.ContainsFunc(field.Names, func(id *ast.Ident) bool { return id.Name == "db" }) {
				continue
			}
			star, ok := field.Type.(*ast.StarExpr)
			if !ok {
				return false
			}
			sel, ok := star.X.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "DB" {
				return false
			}
			x, ok := sel.X.(*ast.Ident)
			return ok && f.imports()[x.Name] == "gorm.io/gorm"
		}
	}
	return false
}

// declShape 返回包级声明 d（在文件 f 里）的样子，用来比较目标模块的共用工具和样板的是不是一样：函数是类型参数、
// 各个参数和返回值的类型，不看参数名；别的是声明的种类（type、var、const）。类型照源码里写的比，
// 所以导入用了别的别名、类型参数换了名字时也算不一样。
func declShape(f *goFile, d ast.Decl) string {
	fn, ok := d.(*ast.FuncDecl)
	if !ok {
		if g, ok := d.(*ast.GenDecl); ok {
			return g.Tok.String()
		}
		return ""
	}
	text := func(start, end token.Pos) string { return strings.Join(strings.Fields(f.text(start, end)), " ") }
	types := func(list *ast.FieldList) string {
		if list == nil {
			return ""
		}
		var ts []string
		for _, field := range list.List {
			t := text(field.Type.Pos(), field.Type.End())
			for range max(1, len(field.Names)) {
				ts = append(ts, t)
			}
		}
		return strings.Join(ts, ", ")
	}
	shape := "func"
	if tp := fn.Type.TypeParams; tp != nil && len(tp.List) > 0 {
		shape += "[" + text(tp.List[0].Pos(), tp.List[len(tp.List)-1].End()) + "]"
	}
	shape += "(" + types(fn.Type.Params) + ")"
	if results := types(fn.Type.Results); results != "" {
		shape += " (" + results + ")"
	}
	return shape
}

// resourceRenames 返回给新资源的文件改名的规则：renames 是包（相对模块目录）→ 这个包的文件用的规则，
// qualified 是包名 → 这个包导出的名字 → 新名字，给没有导入的 doc.go 用（见 renameQualified）。
// importPath 是目标模块的导入路径，words 把 resourceRenamed 里样板的词形换成新资源的。
func resourceRenames(importPath string, words *strings.Replacer) (renames map[string]identRenames, qualified map[string]map[string]string) {
	renames, qualified = map[string]identRenames{}, map[string]map[string]string{}
	imported := map[string]map[string]string{}
	own := map[string]map[string]string{}
	for pkg, names := range resourceRenamed {
		own[pkg] = map[string]string{}
		exported := map[string]string{} // 别的包只能引用导出的名字
		for from, to := range names {
			own[pkg][from] = words.Replace(to)
			if ast.IsExported(from) {
				exported[from] = own[pkg][from]
			}
		}
		imported[importPath+"/"+pkg], qualified[path.Base(pkg)] = exported, exported
	}
	for pkg, names := range own {
		var prose []string
		for _, name := range slices.Sorted(maps.Keys(names)) {
			if !slices.Contains(resourceNoProse, name) {
				prose = append(prose, name)
			}
		}
		renames[pkg] = identRenames{own: names, imported: imported, prose: prose}
	}
	return renames, qualified
}

// renameQualified 返回把 src 里整词出现的“包名.名字”按 names（包名 → 名字 → 新名字）换掉之后的内容。
// 给只有包文档的 doc.go 用：rename 按文件的导入认包名，doc.go 没有导入，它提到的别的包的名字 rename 认不出来。
func renameQualified(src []byte, names map[string]map[string]string) []byte {
	var edits []textEdit
	for pkg, renamed := range names {
		for from, to := range renamed {
			for _, i := range wordIndexes(string(src), pkg+"."+from) {
				start := i + len(pkg) + 1
				edits = append(edits, textEdit{start, start + len(from), to})
			}
		}
	}
	return applyEdits(src, edits)
}

// resourceGoFile 返回渲染好的样板文件 src 在目标模块里的内容，name 是它在项目里的路径：按 r 改名，去掉目标模块已有的
// 共用工具 have；stripDoc 为 true 时去掉 package 上面的包文档（目标的这个包已经有包文档了）。
// 删完之后没有声明时返回 nil：这个文件目标模块用不到。
func resourceGoFile(name string, src []byte, r identRenames, have []string, stripDoc bool) ([]byte, error) {
	f, err := parseGoFile(name, src)
	if err != nil {
		return nil, err
	}
	out, err := f.rename(r)
	if err != nil {
		return nil, err
	}
	if f, err = parseGoFile(name, out); err != nil {
		return nil, err
	}
	if stripDoc && f.ast.Doc != nil {
		out = slices.Concat(f.src[:f.offset(f.ast.Doc.Pos())], f.src[f.offset(f.ast.Package):])
		if f, err = parseGoFile(name, out); err != nil {
			return nil, err
		}
	}
	if len(have) > 0 {
		if out, err = f.without(have); err != nil {
			return nil, err
		}
		if f, err = parseGoFile(name, out); err != nil {
			return nil, err
		}
	}
	declares := slices.ContainsFunc(f.ast.Decls, func(d ast.Decl) bool {
		g, ok := d.(*ast.GenDecl)
		return !ok || g.Tok != token.IMPORT
	})
	if !declares {
		return nil, nil
	}
	if out, err = format.Source(out); err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return out, nil
}

// planCode 把新资源的 Go 文件记进 p.files：渲染好的样板 sample 里新资源要的文件（resourceFiles），按 resourceRenamed 改名，
// 去掉模块 m 已有的共用工具 have。目标的某个目录还没有 Go 文件时带上样板这个包的 doc.go，已经有时去掉新文件自己带的包文档
// （样板 biz/biztest 的包文档写在 repo.go 里）。要新建的文件已经存在、或者要声明的名字模块的那个包里已经有时，
// 返回包装 errResourceExists 的错误。
func (p *resourcePlan) planCode(ctx context.Context, root, importPath string, m resourceModule, sample map[string][]byte, have map[string][]string, words *strings.Replacer) error {
	exists := func(msg string) error { return clilang.WrapError(msg, errResourceExists) }
	renames, qualified := resourceRenames(importPath, words)
	vars := map[string]any{"Name": p.names.module, "Resource": p.names.singular}
	type newFile struct {
		name string
		data []byte
	}
	for _, pkg := range resourcePackages {
		rp := m[pkg]
		var files []newFile
		if doc, ok := sample[pkg+"/doc.go"]; ok && rp.empty() {
			name := path.Join(rp.dir, "doc.go")
			f, err := parseGoFile(name, doc)
			if err != nil {
				return err
			}
			out, err := f.rename(renames[pkg])
			if err != nil {
				return err
			}
			files = append(files, newFile{name, renameQualified(out, qualified)})
		}
		for _, rf := range resourceFiles(p.names.singular) {
			src, ok := sample[rf.sample]
			if !ok || path.Dir(rf.sample) != pkg {
				continue // 没渲染出来的是功能没打开，如没有 HTTP 接口时的 entry/http.go
			}
			name := path.Join(p.dir, rf.target)
			data, err := resourceGoFile(name, src, renames[pkg], have[pkg], !rp.empty())
			if err != nil {
				return err
			}
			if data != nil {
				files = append(files, newFile{name, data})
			}
		}
		for _, nf := range files {
			vars["File"] = nf.name
			if _, err := os.Lstat(filepath.Join(root, filepath.FromSlash(nf.name))); err == nil {
				return exists(mlang.T(ctx, "{{.File}} already exists: module {{.Name}} already has the resource {{.Resource}}, or uses the file for something else; choose another resource name", vars))
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			}
			f, err := parseGoFile(nf.name, nf.data)
			if err != nil {
				return err
			}
			for _, d := range f.ast.Decls {
				for _, name := range declNames(d) {
					if name == "_" {
						continue
					}
					if tf, _ := rp.find(name, true); tf != nil {
						vars["File"], vars["Decl"] = tf.name, name
						return exists(mlang.T(ctx, "{{.File}} already declares {{.Decl}}, which the code of the new resource declares too: module {{.Name}} already has the resource {{.Resource}}, or uses the name for something else; choose another resource name", vars))
					}
				}
			}
			p.addFile(nf.name, nf.data)
		}
	}
	return nil
}

// planMigrations 把新资源的迁移记进 p.files 和 p.migrations：取样板里项目数据库（s.DB）的那份，内容和迁移名换词形，
// 文件名里和开头注释里的模块是目标模块。分组是模块已有的迁移所在的分组，还没有迁移时是 templates.DefaultGroup；序号接在这个分组
// 最大的后面，日期是 now 的日期。项目里已经有同名的迁移（任何分组）时返回包装 errResourceExists 的错误，
// 模块的迁移分在几个分组时返回包装 errResourceMismatch 的错误。
func (p *resourcePlan) planMigrations(ctx context.Context, root string, s stack, mk fileMaker, now time.Time) error {
	list, err := moduleMigrations(mk.src, templates.DefaultGroup, templates.SampleModule, s.DB)
	if err != nil {
		return err
	}
	names := make([]string, len(list)) // 迁移名，如 create_order_items
	for i, tm := range list {
		names[i] = mk.r.Replace(tm.name)
	}

	dirs, err := os.ReadDir(filepath.Join(root, templates.MigrationsDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var groups []string // 模块已有的迁移所在的分组
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		entries, err := os.ReadDir(filepath.Join(root, templates.MigrationsDir, d.Name()))
		if err != nil {
			return err
		}
		for _, e := range entries {
			f, ok := mmigrate.ParseFile(e.Name())
			switch {
			case !ok || e.IsDir():
			case slices.Contains(names, f.Name):
				return clilang.WrapError(mlang.T(ctx, "a migration named {{.Migration}} already exists: {{.File}}; choose another resource name, or another plural with --plural",
					map[string]any{"Migration": f.Name, "File": path.Join(templates.MigrationsDir, d.Name(), e.Name())}), errResourceExists)
			case f.Module == p.names.module && !slices.Contains(groups, d.Name()):
				groups = append(groups, d.Name())
			}
		}
	}
	if len(groups) > 1 {
		return clilang.WrapError(mlang.T(ctx, "the migrations of module {{.Name}} are in several groups of {{.Dir}} ({{.Groups}}), so the group of the new table cannot be chosen; add the resource by hand, see {{.Doc}} in the project",
			map[string]any{"Name": p.names.module, "Dir": templates.MigrationsDir, "Groups": strings.Join(groups, ", "), "Doc": resourceDoc}), errResourceMismatch)
	}
	group := templates.DefaultGroup
	if len(groups) == 1 {
		group = groups[0]
	}
	last, err := lastMigration(filepath.Join(root, templates.MigrationsDir, group))
	if err != nil {
		return err
	}
	for i, tm := range list {
		data, err := mk.migration(tm.file)
		if err != nil {
			return err
		}
		// 样板开头说的“模块 product 的表”换完词形成了资源名，表是目标模块的，见 fixResourceWording
		text, err := replaceOnce(string(data), "模块 "+p.names.singular+" 的表", "模块 "+p.names.module+" 的表")
		if err != nil {
			return fmt.Errorf("%s: %w", tm.file, err)
		}
		file := path.Join(templates.MigrationsDir, group, migrationName(last+i+1, now, names[i], p.names.module, tm.driver))
		p.addFile(file, []byte(text))
		p.migrations = append(p.migrations, file)
	}
	return nil
}

// planResourceTranslations 返回给模块（目录 dir）的翻译文件补上新资源的译文要做的修改：渲染好的样板 sample 的
// translations/ 下每个文件里、模块的同名文件还没有的条目补进去，已有的条目不动，都有时没有修改。
// 模块没有这个文件时返回包装 errResourceMismatch 的错误。
func planResourceTranslations(ctx context.Context, root, dir string, n resourceNames, sample map[string][]byte) ([]fileEdit, error) {
	var edits []fileEdit
	for _, name := range slices.Sorted(maps.Keys(sample)) {
		if path.Dir(name) != "translations" {
			continue
		}
		file := path.Join(dir, name)
		before, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
		if errors.Is(err, fs.ErrNotExist) {
			return nil, clilang.WrapError(mlang.T(ctx, "module {{.Name}} has no {{.File}}, where the translations of the new resource go; add the resource by hand, see {{.Doc}} in the project",
				map[string]any{"Name": n.module, "File": file, "Doc": resourceDoc}), errResourceMismatch)
		}
		if err != nil {
			return nil, err
		}
		after, err := addTranslations(before, sample[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		if !bytes.Equal(before, after) {
			edits = append(edits, fileEdit{File: file, Before: string(before), After: string(after)})
		}
	}
	return edits, nil
}

// translationEntry 是翻译文件里的一条：表头 ["原文"] 和它下面的字段。
type translationEntry struct {
	id   string
	text string // 表头和字段的那几行，每行带换行符
}

// translationHeader 报告翻译文件的一行 line 是不是一条的表头（["原文"]），是的话返回原文。
func translationHeader(line string) (id string, ok bool) {
	s := strings.TrimSpace(line)
	end := strings.LastIndex(s, "]")
	if !strings.HasPrefix(s, "[") || strings.HasPrefix(s, "[[") || end < 0 {
		return "", false
	}
	if rest := strings.TrimSpace(s[end+1:]); rest != "" && !strings.HasPrefix(rest, "#") {
		return "", false
	}
	key := strings.TrimSpace(s[1:end])
	switch {
	case len(key) >= 2 && key[0] == '"':
		// TOML 基本字符串的转义 Go 都认
		if id, err := strconv.Unquote(key); err == nil {
			return id, true
		}
	case len(key) >= 2 && key[0] == '\'' && key[len(key)-1] == '\'':
		return key[1 : len(key)-1], true
	}
	return key, key != ""
}

// addTranslations 返回把翻译文件 sample 里、翻译文件 before 还没有的条目补进 before 之后的内容，都有时原样返回 before。
// before 里已有的条目、注释和它们的顺序都不动。
//
// 补的条目放在项目的 make lang（lang extract，见 mlang/extract 的 WriteFile）会放的位置：它把条目按原文的字节序排，
// 条目之间空一行。所以每条插在第一个原文比它大的条目前面，没有这样的条目时接在末尾：before 本来是排好的话，
// 补完还是排好的，以后执行 make lang 不会因为这次补的条目重排文件。
func addTranslations(before, sample []byte) ([]byte, error) {
	var have map[string]any
	if err := toml.Unmarshal(before, &have); err != nil {
		return nil, err
	}
	var missing []translationEntry
	for line := range strings.Lines(string(sample)) {
		id, ok := translationHeader(line)
		switch {
		case ok:
			if _, found := have[id]; found {
				missing = append(missing, translationEntry{}) // 占位：它的字段不能接到上一条后面
			} else {
				missing = append(missing, translationEntry{id: id, text: line})
			}
		case strings.TrimSpace(line) != "" && len(missing) > 0 && missing[len(missing)-1].id != "":
			missing[len(missing)-1].text += line
		}
	}
	missing = slices.DeleteFunc(missing, func(e translationEntry) bool { return e.id == "" })
	if len(missing) == 0 {
		return before, nil
	}
	slices.SortStableFunc(missing, func(a, b translationEntry) int { return cmp.Compare(a.id, b.id) })

	crlf := bytes.Contains(before, []byte("\r\n"))
	lines := strings.SplitAfter(strings.ReplaceAll(string(before), "\r\n", "\n"), "\n")
	type header struct {
		id   string
		line int // 这一条从哪一行开始，表头上面紧挨着的注释算它的
	}
	var headers []header
	for i, line := range lines {
		if id, ok := translationHeader(line); ok {
			start := i
			for start > 0 && strings.HasPrefix(strings.TrimSpace(lines[start-1]), "#") {
				start--
			}
			headers = append(headers, header{id, start})
		}
	}
	at := map[int][]string{} // 行号 → 插在这一行前面的条目
	var tail []string        // 接在末尾的条目
	for _, e := range missing {
		text := e.text
		if !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		if i := slices.IndexFunc(headers, func(h header) bool { return h.id > e.id }); i >= 0 {
			at[headers[i].line] = append(at[headers[i].line], text+"\n")
		} else {
			tail = append(tail, text)
		}
	}
	var b strings.Builder
	for i, line := range lines {
		for _, text := range at[i] {
			b.WriteString(text)
		}
		b.WriteString(line)
	}
	out := b.String()
	if len(tail) > 0 {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		if strings.TrimSpace(out) != "" && !strings.HasSuffix(out, "\n\n") {
			out += "\n"
		}
		out += strings.Join(tail, "\n")
	}
	if crlf {
		out = strings.ReplaceAll(out, "\n", "\r\n")
	}
	return []byte(out), nil
}

// planRegistration 算出把资源接进模块的 module.go 的修改（见 resourceRegistration），记进 p.files.edits 的最后。
// module.go 不是能自动加的写法时不算错：原因记在 p.registerErr，module.go 不动。要加的代码都记在 p.register。
// 项目的 module 路径是 modulePath。
func (p *resourcePlan) planRegistration(root, modulePath string) error {
	src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p.moduleFile)))
	if err != nil {
		return err
	}
	// 名字用相对项目根目录的路径：resourceRegistration 按它认模块自己的包
	f, err := parseGoFile(p.moduleFile, src)
	if err != nil {
		return err
	}
	reg := newResourceRegistration(f, p.names, p.http)
	p.register = reg.lines()
	e := newGoEditor(f)
	if p.registerErr = reg.add(e, modulePath, p.dir); p.registerErr != nil {
		return nil // add 出错后 e 不能再用
	}
	// 要用的包名被别的导入占用时是 result 报错，也当作定不了位置
	data, err := e.result(modulePath)
	if err != nil {
		p.registerErr = err
		return nil
	}
	p.registered = true
	p.files.edits = append(p.files.edits, fileEdit{File: p.moduleFile, Before: f.orig, After: string(data)})
	return nil
}

// printResourceAdd 把 module resource add 做了什么、要手工加进 module.go 的代码和下一步写到 out；
// --dry-run 时说成会做的事，不写下一步。
func printResourceAdd(ctx context.Context, out io.Writer, p *resourcePlan, opts resourceAddOptions) {
	vars := map[string]any{"Name": p.names.module, "Resource": p.names.singular, "File": p.moduleFile}
	if opts.DryRun {
		p.files.print(ctx, out, mlang.T(ctx, "Would add resource {{.Resource}} to module {{.Name}}", vars),
			mlang.T(ctx, "Would create files:"), mlang.T(ctx, "Would change files:"))
	} else {
		p.files.print(ctx, out, mlang.T(ctx, "Added resource {{.Resource}} to module {{.Name}}", vars),
			mlang.T(ctx, "Created files:"), mlang.T(ctx, "Changed files:"))
	}
	if !p.registered {
		vars["Err"] = p.registerErr
		if p.http {
			fmt.Fprintln(out, mlang.T(ctx, "Could not add the resource to {{.File}} ({{.Err}}); its commands and routes do not work until you add these there:", vars))
		} else {
			fmt.Fprintln(out, mlang.T(ctx, "Could not add the resource to {{.File}} ({{.Err}}); its commands do not work until you add these there:", vars))
		}
		// 每处先是一行以冒号结尾的说明，再是代码（见 resourceRegistration.lines），代码比说明多缩进两格。
		// 说明里是 module.go 里的名字，照着改代码用的，和代码一样不翻译
		for _, l := range p.register {
			indent := "    "
			if strings.HasSuffix(l, ":") {
				indent = "  "
			}
			fmt.Fprintln(out, strings.TrimRight(indent+l, " "))
		}
	}
	if opts.DryRun {
		return // 什么都没改，没有下一步
	}
	fmt.Fprintf(out, "\n%s\n", mlang.T(ctx, "Next steps:"))
	if !p.registered {
		fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "make the changes listed above by hand"))
	}
	fmt.Fprintf(out, "  make init      # %s\n", mlang.T(ctx, "apply the new migration"))
	fmt.Fprintf(out, "  go test ./%s/...\n", p.dir)
	fmt.Fprintf(out, "  go run ./cmd/app %s create --name test\n", p.names.singular)
	if p.http {
		// 列表按 page、size 分页，默认值和上限同样板 biz 包的 defaultSize 和 ListXxxParams 的校验
		fmt.Fprintf(out, "  curl 'localhost:8080/%s?page=1&size=20'   # %s\n", p.names.plural,
			mlang.T(ctx, "with make run in another terminal; the list pages with page (from 1) and size (default 20, at most 100)"))
	}
	// 迁移文件名里的模块段是模块名，不是资源名
	fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "then change the fields in biz, data, service and the migration; once the migration is applied, add new ones with drugox migrate new {{.Name}} <name>", vars))
	fmt.Fprintf(out, "  %s\n", mlang.T(ctx, "a resource that has little to do with module {{.Name}} is simpler to keep in a module of its own: generate that with drugox module new", vars))
}
