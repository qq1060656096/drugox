package cli

import (
	"go/format"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates"
)

// TestGoEditorImports 检查导入加在同一种的后面，没有同一种的时另起一组；已经有的不再加。
func TestGoEditorImports(t *testing.T) {
	const mqueue, service = drugoxPath + "/mqueue", "myapp/internal/module/book/service"
	tests := []struct{ name, src, want string }{
		{"no imports", "package a\n", "package a\n\nimport (\n\t\"errors\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n"},
		{"single import", "package a\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n",
			"package a\n\nimport \"fmt\"\n\nimport (\n\t\"errors\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n\nvar _ = fmt.Sprint\n"},
		{"same kinds", "package a\n\nimport (\n\t\"fmt\" // 格式化\n\n\t\"" + drugoxPath + "/app\"\n\n\t\"myapp/internal/infra/idb\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"fmt\" // 格式化\n\n\t\"" + drugoxPath + "/app\"\n\t\"" + mqueue + "\"\n\n\t\"myapp/internal/infra/idb\"\n\t\"" + service + "\"\n)\n"},
		{"only third party", "package a\n\nimport (\n\t// 路由\n\t\"example.com/chi\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\n\t// 路由\n\t\"example.com/chi\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n"},
		{"already there", "package a\n\nimport (\n\t\"errors\"\n\t\"" + mqueue + "\"\n\t\"" + service + "\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"" + mqueue + "\"\n\t\"" + service + "\"\n)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parseGoFile("a.go", []byte(tt.src))
			require.NoError(t, err)
			e := newGoEditor(f)
			e.paths = []string{service, mqueue, "errors"}
			out, err := e.result("myapp")
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
		})
	}
}

// TestGoEditorKeepsText 检查原来没有 gofmt 过的文件不重新格式化，CRLF 换行的文件加完还是 CRLF。
func TestGoEditorKeepsText(t *testing.T) {
	from, err := parseGoFile("from.go", []byte("package a\n\nimport \"errors\"\n\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n"))
	require.NoError(t, err)
	add := func(src string) string {
		f, err := parseGoFile("a.go", []byte(src))
		require.NoError(t, err)
		e := newGoEditor(f)
		e.addDecls(from, []string{"ErrX"}, nil)
		out, err := e.result("myapp")
		require.NoError(t, err)
		return string(out)
	}
	const messy = "package a\n\nimport (\n\t\"errors\"\n)\n\nvar  a   = errors.New( \"a\" )\n"
	assert.Equal(t, messy+"\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n", add(messy))

	const clean = "package a\n\nimport (\n\t\"errors\"\n)\n\nvar a = errors.New(\"a\")\n"
	want := clean + "\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n"
	assert.Equal(t, strings.ReplaceAll(want, "\n", "\r\n"), add(strings.ReplaceAll(clean, "\n", "\r\n")))
}

// goLines 把几行拼成一个 Go 文件的内容。
func goLines(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// TestRenameIdents 检查 rename 改掉包级名字的声明和引用、别的包里的名字和注释里的名字，同名的字段、方法、
// 局部变量和注释里的普通词不动，结果是 gofmt 过的。
func TestRenameIdents(t *testing.T) {
	const bizPath, biztestPath = "myapp/internal/module/order/biz", "myapp/internal/module/order/biz/biztest"
	tests := []struct {
		name string
		r    identRenames
		src  string
		want string
	}{
		{
			name: "declarations and references",
			r:    identRenames{own: map[string]string{"pageMax": "itemPageMax", "errFull": "errItemFull", "record": "itemRecord", "find": "findItem"}},
			src: goLines(
				"package data",
				"",
				`import "errors"`,
				"",
				"// pageMax 是一页最多的条数。",
				"const pageMax = 100",
				"",
				"// errFull 表示超过了 pageMax。",
				`var errFull = errors.New("full")`,
				"",
				"// record 是表的一行。",
				"type record struct {",
				"\tID uint64",
				"}",
				"",
				"// TableName 返回表名。",
				`func (record) TableName() string { return "items" }`,
				"",
				"// toBiz 取出 record 的 ID。",
				"func (rec *record) toBiz() uint64 { return rec.ID }",
				"",
				"// find 读 n 条记录。",
				"func find(n int) ([]record, error) {",
				"\tif n > pageMax {",
				"\t\treturn nil, errFull",
				"\t}",
				"\tone := &record{ID: 1}",
				"\treturn append([]record{*one}, make([]record, n-1)...), nil",
				"}",
				"",
				"// first 读第一条记录。",
				"func first() (rec record, err error) {",
				"\trecs, err := find(1)",
				"\tif err != nil {",
				"\t\treturn record{}, err",
				"\t}",
				"\treturn recs[0], nil",
				"}",
			),
			want: goLines(
				"package data",
				"",
				`import "errors"`,
				"",
				"// itemPageMax 是一页最多的条数。",
				"const itemPageMax = 100",
				"",
				"// errItemFull 表示超过了 pageMax。",
				`var errItemFull = errors.New("full")`,
				"",
				"// itemRecord 是表的一行。",
				"type itemRecord struct {",
				"\tID uint64",
				"}",
				"",
				"// TableName 返回表名。",
				`func (itemRecord) TableName() string { return "items" }`,
				"",
				"// toBiz 取出 record 的 ID。",
				"func (rec *itemRecord) toBiz() uint64 { return rec.ID }",
				"",
				"// findItem 读 n 条记录。",
				"func findItem(n int) ([]itemRecord, error) {",
				"\tif n > itemPageMax {",
				"\t\treturn nil, errItemFull",
				"\t}",
				"\tone := &itemRecord{ID: 1}",
				"\treturn append([]itemRecord{*one}, make([]itemRecord, n-1)...), nil",
				"}",
				"",
				"// first 读第一条记录。",
				"func first() (rec itemRecord, err error) {",
				"\trecs, err := findItem(1)",
				"\tif err != nil {",
				"\t\treturn itemRecord{}, err",
				"\t}",
				"\treturn recs[0], nil",
				"}",
			),
		},
		{
			name: "selectors and methods are left alone",
			r:    identRenames{own: map[string]string{"Command": "ItemCommand", "find": "findItem"}},
			src: goLines(
				"package entry",
				"",
				`import "github.com/spf13/cobra"`,
				"",
				"// Command 返回命令。",
				"func Command() *cobra.Command {",
				"\tcmd := &cobra.Command{Use: \"item\"}",
				"\tcmd.AddCommand(Command())",
				"\treturn cmd",
				"}",
				"",
				"type handler struct{}",
				"",
				"// find 是 handler 的方法，和包级的 find 无关。",
				"func (h handler) find() int { return find() + h.find() }",
				"",
				"func find() int { return 1 }",
			),
			want: goLines(
				"package entry",
				"",
				`import "github.com/spf13/cobra"`,
				"",
				"// ItemCommand 返回命令。",
				"func ItemCommand() *cobra.Command {",
				"\tcmd := &cobra.Command{Use: \"item\"}",
				"\tcmd.AddCommand(ItemCommand())",
				"\treturn cmd",
				"}",
				"",
				"type handler struct{}",
				"",
				"// find 是 handler 的方法，和包级的 find 无关。",
				"func (h handler) find() int { return findItem() + h.find() }",
				"",
				"func findItem() int { return 1 }",
			),
		},
		{
			name: "field names and struct literal keys are left alone",
			r:    identRenames{own: map[string]string{"find": "itemFind", "seed": "itemSeed", "last": "itemLast"}},
			src: goLines(
				"package a",
				"",
				"const find = 3",
				"",
				"type T struct {",
				"\tfind int",
				"\tseed string",
				"}",
				"",
				"type index map[int]string",
				"",
				`var seed = T{find: 1, seed: "x"}`,
				"",
				"var (",
				"\tbyKey  = map[int]string{find: seed.seed}",
				"\tbyType = index{find: \"x\"}",
				"\tbyPos  = []string{find: \"x\"}",
				"\tnested = []map[int]T{{find: {find: find}}}",
				"\tother  = pkg.T{find: find}",
				"\tlate   = map[int]string{last: \"x\"}",
				")",
				"",
				"const last = 4",
				"",
				"func f() int { return seed.find }",
			),
			want: goLines(
				"package a",
				"",
				"const itemFind = 3",
				"",
				"type T struct {",
				"\tfind int",
				"\tseed string",
				"}",
				"",
				"type index map[int]string",
				"",
				`var itemSeed = T{find: 1, seed: "x"}`,
				"",
				"var (",
				"\tbyKey  = map[int]string{itemFind: itemSeed.seed}",
				"\tbyType = index{itemFind: \"x\"}",
				"\tbyPos  = []string{itemFind: \"x\"}",
				"\tnested = []map[int]T{{itemFind: {find: itemFind}}}",
				"\tother  = pkg.T{find: itemFind}",
				"\tlate   = map[int]string{itemLast: \"x\"}",
				")",
				"",
				"const itemLast = 4",
				"",
				"func f() int { return itemSeed.find }",
			),
		},
		{
			name: "local variables and parameters hide the name",
			r:    identRenames{own: map[string]string{"find": "findItem", "seed": "itemSeed"}},
			src: goLines(
				"package a",
				"",
				"var seed = []int{1}",
				"",
				"func f() int {",
				"\tseed := 1",
				"\treturn seed",
				"}",
				"",
				"func g(seed int) (find int) {",
				"\tfind = seed",
				"\treturn find",
				"}",
				"",
				"func h() int {",
				"\tn := find() + seed[0]",
				"\tfind := n",
				"\treturn find",
				"}",
				"",
				"func find() int { return len(seed) }",
			),
			want: goLines(
				"package a",
				"",
				"var itemSeed = []int{1}",
				"",
				"func f() int {",
				"\tseed := 1",
				"\treturn seed",
				"}",
				"",
				"func g(seed int) (find int) {",
				"\tfind = seed",
				"\treturn find",
				"}",
				"",
				"func h() int {",
				"\tn := findItem() + itemSeed[0]",
				"\tfind := n",
				"\treturn find",
				"}",
				"",
				"func findItem() int { return len(itemSeed) }",
			),
		},
		{
			name: "names declared in other files of the package",
			r:    identRenames{own: map[string]string{"TestRepo": "TestItemRepo", "record": "itemRecord", "toRecord": "toItemRecord", "find": "findItem", "testing": "itemTesting"}},
			src: goLines(
				"package data",
				"",
				`import "testing"`,
				"",
				"func TestRepo(t *testing.T) {",
				"\trec := toRecord(1)",
				"\tvar got record",
				"\tif got != rec {",
				"\t\tt.Fatal(find)",
				"\t}",
				"}",
			),
			want: goLines(
				"package data",
				"",
				`import "testing"`,
				"",
				"func TestItemRepo(t *testing.T) {",
				"\trec := toItemRecord(1)",
				"\tvar got itemRecord",
				"\tif got != rec {",
				"\t\tt.Fatal(findItem)",
				"\t}",
				"}",
			),
		},
		{
			name: "names of imported packages",
			r: identRenames{imported: map[string]map[string]string{
				bizPath:     {"ErrNotFound": "ErrItemNotFound", "StatusActive": "ItemStatusActive"},
				biztestPath: {"Repo": "ItemRepo", "NewRepo": "NewItemRepo"},
			}},
			src: goLines(
				"package entry",
				"",
				"import (",
				"\t\"errors\"",
				"",
				"\tb \"myapp/internal/module/order/biz\"",
				"\t\"myapp/internal/module/order/biz/biztest\"",
				"\t\"myapp/internal/module/order/service\"",
				")",
				"",
				"func check(err error) bool {",
				"\tvar repo *biztest.Repo = biztest.NewRepo()",
				"\t_ = service.ErrNotFound",
				"\treturn repo != nil && errors.Is(err, b.ErrNotFound) && b.StatusActive != \"\"",
				"}",
				"",
				"func local() string {",
				"\tb := struct{ ErrNotFound string }{}",
				"\treturn b.ErrNotFound",
				"}",
			),
			want: goLines(
				"package entry",
				"",
				"import (",
				"\t\"errors\"",
				"",
				"\tb \"myapp/internal/module/order/biz\"",
				"\t\"myapp/internal/module/order/biz/biztest\"",
				"\t\"myapp/internal/module/order/service\"",
				")",
				"",
				"func check(err error) bool {",
				"\tvar repo *biztest.ItemRepo = biztest.NewItemRepo()",
				"\t_ = service.ErrNotFound",
				"\treturn repo != nil && errors.Is(err, b.ErrItemNotFound) && b.ItemStatusActive != \"\"",
				"}",
				"",
				"func local() string {",
				"\tb := struct{ ErrNotFound string }{}",
				"\treturn b.ErrNotFound",
				"}",
			),
		},
		{
			name: "comments",
			r: identRenames{
				own:      map[string]string{"HTTP": "ItemHTTP", "NewHTTP": "NewItemHTTP", "httpError": "itemHTTPError"},
				imported: map[string]map[string]string{bizPath: {"ErrNotFound": "ErrItemNotFound"}},
				prose:    []string{"NewHTTP", "httpError"},
			},
			src: goLines(
				"package entry",
				"",
				`import "myapp/internal/module/order/biz"`,
				"",
				"// HTTP 是本模块的 HTTP 接口，错误的转换见 httpError；HTTP 状态码见 mhttpx.httpError。",
				"type HTTP struct{}",
				"",
				"// NewHTTP 创建 HTTP 接口。",
				"func NewHTTP() *HTTP { return &HTTP{} }",
				"",
				"// httpError 把 biz.ErrNotFound 转成 404，别的错误（如 service.ErrNotFound、xbiz.ErrNotFound）原样返回。",
				"// 调用方是 NewHTTP 创建的接口，不是 NewHTTPServer、httpErrors。",
				"func httpError(err error) error {",
				"\tif err == biz.ErrNotFound { // 见 httpError 的注释",
				"\t\treturn nil",
				"\t}",
				"\treturn err",
				"}",
			),
			want: goLines(
				"package entry",
				"",
				`import "myapp/internal/module/order/biz"`,
				"",
				"// ItemHTTP 是本模块的 HTTP 接口，错误的转换见 itemHTTPError；HTTP 状态码见 mhttpx.httpError。",
				"type ItemHTTP struct{}",
				"",
				"// NewItemHTTP 创建 HTTP 接口。",
				"func NewItemHTTP() *ItemHTTP { return &ItemHTTP{} }",
				"",
				"// itemHTTPError 把 biz.ErrItemNotFound 转成 404，别的错误（如 service.ErrNotFound、xbiz.ErrNotFound）原样返回。",
				"// 调用方是 NewItemHTTP 创建的接口，不是 NewHTTPServer、httpErrors。",
				"func itemHTTPError(err error) error {",
				"\tif err == biz.ErrItemNotFound { // 见 itemHTTPError 的注释",
				"\t\treturn nil",
				"\t}",
				"\treturn err",
				"}",
			),
		},
		{
			name: "columns are aligned again",
			r:    identRenames{own: map[string]string{"find": "findItem", "seed": "itemSeed"}},
			src: goLines(
				"package a",
				"",
				"type T struct {",
				"\ta   find",
				"\tbcd int // 说明",
				"}",
				"",
				"type find int",
				"",
				"var (",
				"\tseed = 1",
				"\tx    = seed",
				")",
			),
			want: goLines(
				"package a",
				"",
				"type T struct {",
				"\ta   findItem",
				"\tbcd int // 说明",
				"}",
				"",
				"type findItem int",
				"",
				"var (",
				"\titemSeed = 1",
				"\tx        = itemSeed",
				")",
			),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parseGoFile("a.go", []byte(tt.src))
			require.NoError(t, err)
			out, err := f.rename(tt.r)
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
			assertGofmt(t, out)
			assert.Equal(t, tt.src, string(f.src), "the file itself is left as it was")
		})
	}

	// 真实的样板：要改的函数叫 Command，同一个文件里到处是 cobra.Command、cmd.AddCommand
	t.Run("module template", func(t *testing.T) {
		src := readFS(t, templates.Module(), templates.ModuleRoot+"/product/entry/cmd.go")
		f, err := parseGoFile("cmd.go", []byte(src))
		require.NoError(t, err)
		out, err := f.rename(identRenames{own: map[string]string{"Command": "ProductCommand"}})
		require.NoError(t, err)
		got := string(out)
		assertGofmt(t, out)
		assert.Equal(t, strings.Count(src, "cobra.Command"), strings.Count(got, "cobra.Command"), "cobra.Command is another package's name")
		assert.Equal(t, strings.Count(src, "AddCommand"), strings.Count(got, "AddCommand"), "AddCommand is a method")
		assert.Equal(t, 1, strings.Count(got, "func ProductCommand("), "the declaration is renamed")
		assert.NotContains(t, got, "func Command(")
		assert.Contains(t, got, "// ProductCommand 返回本模块的命令行入口", "the doc comment follows the name")
		assert.Contains(t, got, "func createCommand(", "names that are not listed stay")
	})
}

// assertGofmt 检查 src 能解析，而且是 gofmt 过的。
func assertGofmt(t *testing.T, src []byte) {
	t.Helper()
	formatted, err := format.Source(src)
	require.NoError(t, err, "the result parses")
	assert.Equal(t, string(formatted), string(src), "the result is gofmt'ed")
}

// TestWithoutDecls 检查 without 只删列出的声明和它的文档注释，因此用不到的导入一起去掉，别的导入、
// 不属于任何声明的注释留着；删掉会改变留下的名字时报错。
func TestWithoutDecls(t *testing.T) {
	tests := []struct {
		name    string
		names   []string
		src     string
		want    string
		wantErr string
	}{
		{
			name:  "function with its doc comment and the imports only it used",
			names: []string{"parseID"},
			src: goLines(
				"package entry",
				"",
				"import (",
				"\t\"encoding/json\"",
				"\t\"net/http\"",
				"\t\"strconv\"",
				"",
				"\t\"github.com/go-chi/chi/v5\"",
				")",
				"",
				"// parseID 解析路径参数 id。",
				"func parseID(r *http.Request) (uint64, error) {",
				"\treturn strconv.ParseUint(chi.URLParam(r, \"id\"), 10, 63)",
				"}",
				"",
				"// printJSON 把 v 写成 JSON。",
				"func printJSON(w http.ResponseWriter, v any) error {",
				"\treturn json.NewEncoder(w).Encode(v)",
				"}",
			),
			want: goLines(
				"package entry",
				"",
				"import (",
				"\t\"encoding/json\"",
				"\t\"net/http\"",
				")",
				"",
				"// printJSON 把 v 写成 JSON。",
				"func printJSON(w http.ResponseWriter, v any) error {",
				"\treturn json.NewEncoder(w).Encode(v)",
				"}",
			),
		},
		{
			name:  "method only",
			names: []string{"T.String"},
			src: goLines(
				"package a",
				"",
				"// T 是一个类型。",
				"type T struct{}",
				"",
				"// String 返回名字。",
				`func (T) String() string { return "t" }`,
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
			want: goLines(
				"package a",
				"",
				"// T 是一个类型。",
				"type T struct{}",
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
		},
		{
			name:  "type without its methods",
			names: []string{"T"},
			src: goLines(
				"package a",
				"",
				"// T 是一个类型。",
				"type T struct{}",
				"",
				"// String 返回名字。",
				`func (T) String() string { return "t" }`,
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
			want: goLines(
				"package a",
				"",
				"// String 返回名字。",
				`func (T) String() string { return "t" }`,
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
		},
		{
			name:  "names the file does not declare are ignored",
			names: []string{"missing", "T.Missing", "String"},
			src: goLines(
				"package a",
				"",
				"// T 是一个类型。",
				"type T struct{}",
				"",
				"// String 返回名字。",
				`func (T) String() string { return "t" }`,
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
			want: goLines(
				"package a",
				"",
				"// T 是一个类型。",
				"type T struct{}",
				"",
				"// String 返回名字。",
				`func (T) String() string { return "t" }`,
				"",
				"// Len 返回长度。",
				"func (*T) Len() int { return 0 }",
			),
		},
		{
			name:  "comments that belong to no declaration stay",
			names: []string{"CreateInput"},
			src: goLines(
				"package service",
				"",
				"import (",
				"\t\"time\"",
				")",
				"",
				"// Input 的 json 标签名是 HTTP 请求体的字段名。",
				"",
				"// CreateInput 是 Create 的输入。",
				"type CreateInput struct {",
				"\tAt time.Time",
				"}",
				"",
				"// 下面是输出。",
				"",
				"// Output 是一条记录。",
				"type Output struct{ ID uint64 }",
			),
			want: goLines(
				"package service",
				"",
				"// Input 的 json 标签名是 HTTP 请求体的字段名。",
				"",
				"// 下面是输出。",
				"",
				"// Output 是一条记录。",
				"type Output struct{ ID uint64 }",
			),
		},
		{
			name:  "one constant of a block",
			names: []string{"StatusInactive"},
			src: goLines(
				"package biz",
				"",
				"// 记录的状态。",
				"const (",
				"\t// StatusActive 是启用。",
				"\tStatusActive = \"active\"",
				"\t// StatusInactive 是停用。",
				"\tStatusInactive = \"inactive\" // 不再显示",
				"\t// StatusGone 是已删除。",
				"\tStatusGone = \"gone\"",
				")",
			),
			want: goLines(
				"package biz",
				"",
				"// 记录的状态。",
				"const (",
				"\t// StatusActive 是启用。",
				"\tStatusActive = \"active\"",
				"\t// StatusGone 是已删除。",
				"\tStatusGone = \"gone\"",
				")",
			),
		},
		{
			name:  "whole block with its doc comment",
			names: []string{"defaultPage", "defaultSize"},
			src: goLines(
				"package a",
				"",
				"// 分页的默认值。",
				"const (",
				"\tdefaultPage = 1",
				"\tdefaultSize = 20",
				")",
				"",
				"var a, b = 1, 2",
				"",
				"func f() int { return a + b }",
			),
			want: goLines(
				"package a",
				"",
				"var a, b = 1, 2",
				"",
				"func f() int { return a + b }",
			),
		},
		{
			name:  "imports still in use or never used stay",
			names: []string{"ErrB"},
			src: goLines(
				"package a",
				"",
				"import (",
				"\t_ \"embed\"",
				"\t\"errors\"",
				"\t\"fmt\"",
				"\t\"os\" // 原来就没用到",
				")",
				"",
				"// ErrA 是错误。",
				`var ErrA = errors.New("a")`,
				"",
				"// ErrB 是错误。",
				`var ErrB = fmt.Errorf("b: %w", errors.New("b"))`,
			),
			want: goLines(
				"package a",
				"",
				"import (",
				"\t_ \"embed\"",
				"\t\"errors\"",
				"\t\"os\" // 原来就没用到",
				")",
				"",
				"// ErrA 是错误。",
				`var ErrA = errors.New("a")`,
			),
		},
		{
			name:  "local variable named like an import does not keep the import",
			names: []string{"a"},
			src: goLines(
				"package a",
				"",
				`import "errors"`,
				"",
				`func a() error { return errors.New("a") }`,
				"",
				"func b() string {",
				"\terrors := struct{ New string }{}",
				"\treturn errors.New",
				"}",
			),
			want: goLines(
				"package a",
				"",
				"func b() string {",
				"\terrors := struct{ New string }{}",
				"\treturn errors.New",
				"}",
			),
		},
		{
			name:  "part of a declaration",
			names: []string{"a"},
			src: goLines(
				"package a",
				"",
				"var a, b = 1, 2",
			),
			wantErr: "cannot remove a without the names declared with it",
		},
		{
			name:  "constant that later ones repeat",
			names: []string{"x"},
			src: goLines(
				"package a",
				"",
				"const (",
				"\tx = iota",
				"\ty",
				")",
			),
			wantErr: "cannot remove x from a constant block",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parseGoFile("a.go", []byte(tt.src))
			require.NoError(t, err)
			out, err := f.without(tt.names)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
			assertGofmt(t, out)
		})
	}

	// 真实的样板：删掉 printJSON，只有它用的 encoding/json 跟着去掉
	t.Run("module template", func(t *testing.T) {
		src := readFS(t, templates.Module(), templates.ModuleRoot+"/product/entry/cmd.go")
		f, err := parseGoFile("cmd.go", []byte(src))
		require.NoError(t, err)
		out, err := f.without([]string{"printJSON"})
		require.NoError(t, err)
		got := string(out)
		assertGofmt(t, out)
		assert.NotContains(t, got, "func printJSON(")
		assert.NotContains(t, got, "// printJSON ", "the doc comment goes with the declaration")
		assert.NotContains(t, got, `"encoding/json"`, "only printJSON used it")
		assert.Contains(t, got, `"github.com/spf13/cobra"`, "the commands still use it")
		assert.Contains(t, got, "return printJSON(cmd, out)", "the callers are left alone")
		assert.Contains(t, got, "func cmdError(")
	})
}
