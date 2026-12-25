package cli

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// 这个文件是给已有的 Go 源码加声明用的：用 go/ast 找位置，只插入文字，原有的代码和注释不变。

// goFile 是解析过的一个 Go 源码文件。
type goFile struct {
	name string // 文件，相对项目根目录，/ 分隔
	src  []byte // 内容，换行符是 LF
	crlf bool   // 原来的换行符是 CRLF，写回去时换回来
	orig string // 原来的内容；文件还不存在时为空
	fset *token.FileSet
	ast  *ast.File
}

// parseGoFile 解析名为 name、内容是 src 的 Go 源码。
func parseGoFile(name string, src []byte) (*goFile, error) {
	f := &goFile{name: name, src: src, orig: string(src), fset: token.NewFileSet()}
	if bytes.Contains(src, []byte("\r\n")) {
		f.crlf, f.src = true, bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	}
	var err error
	if f.ast, err = parser.ParseFile(f.fset, name, f.src, parser.ParseComments|parser.SkipObjectResolution); err != nil {
		return nil, err
	}
	return f, nil
}

// readGoDir 解析项目根目录 root 里目录 dir（相对路径，/ 分隔）下的 Go 文件：files 是普通源码，tests 是测试文件，
// 都按文件名排序。目录不存在时都为空。
func readGoDir(root, dir string) (files, tests []*goFile, err error) {
	entries, err := os.ReadDir(filepath.Join(root, filepath.FromSlash(dir)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	for _, e := range entries {
		if e.IsDir() || path.Ext(e.Name()) != ".go" {
			continue
		}
		name := path.Join(dir, e.Name())
		src, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return nil, nil, err
		}
		f, err := parseGoFile(name, src)
		if err != nil {
			return nil, nil, err
		}
		if strings.HasSuffix(name, "_test.go") {
			tests = append(tests, f)
		} else {
			files = append(files, f)
		}
	}
	return files, tests, nil
}

// offset 返回位置 p 在 f.src 里的偏移量。
func (f *goFile) offset(p token.Pos) int { return f.fset.Position(p).Offset }

// text 返回 f.src 里 [start, end) 的内容。
func (f *goFile) text(start, end token.Pos) string {
	return string(f.src[f.offset(start):f.offset(end)])
}

// declNames 返回包级声明 d 声明的名字：函数、类型、变量、常量是它的名字，方法是 <类型>.<方法>，导入没有名字。
func declNames(d ast.Decl) []string {
	var names []string
	switch d := d.(type) {
	case *ast.FuncDecl:
		name := d.Name.Name
		if d.Recv != nil && len(d.Recv.List) == 1 {
			t := d.Recv.List[0].Type
			if star, ok := t.(*ast.StarExpr); ok {
				t = star.X
			}
			if id, ok := t.(*ast.Ident); ok {
				name = id.Name + "." + name
			}
		}
		names = append(names, name)
	case *ast.GenDecl:
		for _, spec := range d.Specs {
			names = append(names, specNames(spec)...)
		}
	}
	return names
}

// specNames 返回声明里的一项 spec 声明的名字：类型、变量、常量是它的名字，导入没有名字。
func specNames(spec ast.Spec) []string {
	var names []string
	switch spec := spec.(type) {
	case *ast.TypeSpec:
		names = append(names, spec.Name.Name)
	case *ast.ValueSpec:
		for _, n := range spec.Names {
			names = append(names, n.Name)
		}
	}
	return names
}

// findDecl 返回 files 里声明 name（写法见 declNames）和它所在的文件，没有时都是 nil。
func findDecl(files []*goFile, name string) (*goFile, ast.Decl) {
	for _, f := range files {
		for _, d := range f.ast.Decls {
			if slices.Contains(declNames(d), name) {
				return f, d
			}
		}
	}
	return nil, nil
}

// declStart 返回声明 d 的开头，有注释时是注释的开头。
func declStart(d ast.Decl) token.Pos {
	var doc *ast.CommentGroup
	switch d := d.(type) {
	case *ast.FuncDecl:
		doc = d.Doc
	case *ast.GenDecl:
		doc = d.Doc
	}
	if doc != nil {
		return doc.Pos()
	}
	return d.Pos()
}

// imports 返回 f 的导入：文件里用的包名（没有别名时是路径的最后一段）→ 路径。不含 _ 和 . 导入。
func (f *goFile) imports() map[string]string {
	names := map[string]string{}
	for _, spec := range f.ast.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue // 解析通过的源码里不会有
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			names[name] = p
		}
	}
	return names
}

// usedImports 返回 f 里节点 n 用到的导入路径，按路径排序。
func (f *goFile) usedImports(n ast.Node) []string {
	names := f.imports()
	var used []string
	ast.Inspect(n, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if p, ok := names[id.Name]; ok && !slices.Contains(used, p) {
					used = append(used, p)
				}
			}
		}
		return true
	})
	slices.Sort(used)
	return used
}

// textInsert 是在一段文字的偏移量 at 处插入 text。
type textInsert struct {
	at   int
	text string
}

// goEditor 攒着对一个 Go 文件的插入，最后由 result 一次做完。
type goEditor struct {
	file    *goFile
	inserts []textInsert
	paths   []string // 插入的代码用到的导入路径
}

// newGoEditor 返回修改文件 f 的 goEditor。
func newGoEditor(f *goFile) *goEditor { return &goEditor{file: f} }

// insert 在位置 at 插入 text，text 用到导入路径 paths。同一个位置先插入的在前面。
func (e *goEditor) insert(at token.Pos, text string, paths ...string) {
	e.inserts = append(e.inserts, textInsert{e.file.offset(at), text})
	for _, p := range paths {
		if !slices.Contains(e.paths, p) {
			e.paths = append(e.paths, p)
		}
	}
}

// addDecls 把文件 from 里名字在 names 里的包级声明连同注释抄进来，顺序和 from 里一样：放在声明 before 前面，
// before 为 nil 时放在文件末尾。用到的导入一起加上。
func (e *goEditor) addDecls(from *goFile, names []string, before ast.Decl) {
	for _, d := range from.ast.Decls {
		if !slices.ContainsFunc(declNames(d), func(n string) bool { return slices.Contains(names, n) }) {
			continue
		}
		text := from.text(declStart(d), d.End())
		if before != nil {
			e.insert(declStart(before), text+"\n\n", from.usedImports(d)...)
		} else {
			e.insert(e.file.ast.FileEnd, "\n"+text+"\n", from.usedImports(d)...)
		}
	}
}

// result 返回做完插入、加上缺的导入之后的内容。项目的 module 路径是 modulePath，用来给导入分组。
// 原来的内容是 gofmt 过的才格式化，不去动没格式化过的旧代码。包名已经被别的导入占用时返回错误。
func (e *goEditor) result(modulePath string) ([]byte, error) {
	f := e.file
	imports, err := f.importInserts(e.paths, modulePath)
	if err != nil {
		return nil, err
	}
	out := applyInserts(f.src, append(imports, e.inserts...))
	formatted, err := format.Source(out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.name, err)
	}
	if clean, err := format.Source(f.src); err == nil && bytes.Equal(clean, f.src) {
		out = formatted
	}
	if f.crlf {
		out = bytes.ReplaceAll(out, []byte("\n"), []byte("\r\n"))
	}
	return out, nil
}

// applyInserts 返回在 src 里做完 inserts 之后的内容，同一个位置的按 inserts 里的先后排列。
func applyInserts(src []byte, inserts []textInsert) []byte {
	slices.SortStableFunc(inserts, func(a, b textInsert) int { return a.at - b.at })
	var out bytes.Buffer
	last := 0
	for _, in := range inserts {
		out.Write(src[last:in.at])
		out.WriteString(in.text)
		last = in.at
	}
	out.Write(src[last:])
	return out.Bytes()
}

// importKind 是导入的种类，也是它们在文件里分组的先后：标准库、第三方、drugox、项目自己的包（module 路径是 modulePath）。
func importKind(p, modulePath string) int {
	first, _, _ := strings.Cut(p, "/")
	switch {
	case strings.HasPrefix(p, modulePath+"/"):
		return 3 // 先判断：项目的 module 路径可以没有点（如 myapp），不能当成标准库
	case strings.HasPrefix(p, drugoxPath+"/"):
		return 2
	case strings.Contains(first, "."):
		return 1
	}
	return 0
}

// importInserts 返回给 f 加上导入 paths 里还没有的那些要做的插入：接在同一种导入（见 importKind）的最后一个后面，
// 没有同一种的时另起一组。包名已经被别的路径占用时返回错误。
func (f *goFile) importInserts(paths []string, modulePath string) ([]textInsert, error) {
	have := f.imports()
	var missing [4][]string // 种类 → 要加的行
	for _, p := range slices.Sorted(slices.Values(paths)) {
		name := path.Base(p)
		switch used, ok := have[name]; {
		case ok && used == p:
			continue
		case ok:
			return nil, fmt.Errorf("%s: package name %s is already used by the import of %s", f.name, name, used)
		}
		k := importKind(p, modulePath)
		missing[k] = append(missing[k], strconv.Quote(p))
	}

	// 带括号的 import 块里的导入，按种类记最后一个
	var last [4]*ast.ImportSpec
	var first *ast.ImportSpec
	for _, d := range f.ast.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT || !g.Rparen.IsValid() {
			continue
		}
		for _, s := range g.Specs {
			spec := s.(*ast.ImportSpec)
			if first == nil {
				first = spec
			}
			if p, err := strconv.Unquote(spec.Path.Value); err == nil {
				last[importKind(p, modulePath)] = spec
			}
		}
	}
	if first == nil {
		// 没有这样的块：在 package 或者最后一个 import 声明后面另起一个
		var groups []string
		for _, lines := range missing {
			if len(lines) > 0 {
				groups = append(groups, "\t"+strings.Join(lines, "\n\t")+"\n")
			}
		}
		if len(groups) == 0 {
			return nil, nil
		}
		at := f.ast.Name.End()
		if b := lastImportBlock(f.ast); b != nil {
			at = b.End()
		}
		return []textInsert{{f.offset(at), "\n\nimport (\n" + strings.Join(groups, "\n") + ")"}}, nil
	}

	lineEnd := func(s *ast.ImportSpec) int {
		if s.Comment != nil {
			return f.offset(s.Comment.End())
		}
		return f.offset(s.End())
	}
	var inserts []textInsert
	for k, lines := range missing {
		if len(lines) == 0 {
			continue
		}
		text := strings.Join(lines, "\n\t")
		if last[k] != nil {
			inserts = append(inserts, textInsert{lineEnd(last[k]), "\n\t" + text})
			continue
		}
		before := k - 1
		for before >= 0 && last[before] == nil {
			before--
		}
		if before >= 0 {
			inserts = append(inserts, textInsert{lineEnd(last[before]), "\n\n\t" + text})
			continue
		}
		at := first.Pos()
		if first.Doc != nil {
			at = first.Doc.Pos()
		}
		inserts = append(inserts, textInsert{f.offset(at), text + "\n\n\t"})
	}
	return inserts, nil
}

// 下面是给渲染好的样板用的两个工具：rename 按名字改名，without 删掉声明。它们返回整份重新格式化过的源码
// （换行符是 LF），不像 goEditor 那样只插入文字，所以不用在用户写的文件上。

// scopedFile 是连好了名字的一个文件：每个标识符指的是哪个声明由解析器算好。parseGoFile 跳过了这一步，
// 要区分包级名字和局部名字时用 scopeFile 另外解析一遍。算得更准的 go/types 要把整个包和它依赖的包都读进来，
// 渲染好的样板还没写进项目，做不到。
type scopedFile struct {
	name    string // 文件，报错时用
	src     []byte // 内容，换行符是 LF
	fset    *token.FileSet
	ast     *ast.File
	imports map[string]string   // 文件里用的包名 → 导入路径，见 packageNames
	free    map[*ast.Ident]bool // 指向这个文件之外的标识符：同一个包别的文件里的包级名字、导入的包、内置的名字
	fields  map[*ast.Ident]bool // 复合字面量里当字段名用的 key
}

// scopeFile 解析名为 name、内容是 src 的 Go 源码，连好名字。
func scopeFile(name string, src []byte) (*scopedFile, error) {
	s := &scopedFile{name: name, src: src, fset: token.NewFileSet(), free: map[*ast.Ident]bool{}, fields: map[*ast.Ident]bool{}}
	var err error
	if s.ast, err = parser.ParseFile(s.fset, name, src, parser.ParseComments); err != nil {
		return nil, err
	}
	s.imports = packageNames(s.ast)
	for _, id := range s.ast.Unresolved {
		s.free[id] = true
	}

	// 复合字面量里写成标识符的 key，解析器分不出是字段名还是表达式，一律试着当表达式去连：
	// 这里按字面量的类型分开，字段名记进 fields；是表达式又没连上的（包级名字声明在后面、或者在别的文件里）记进 free
	elided := map[*ast.CompositeLit]ast.Expr{} // 省略了类型的字面量 → 外层字面量给它的类型
	inherit := func(e, typ ast.Expr) {
		if lit, ok := e.(*ast.CompositeLit); ok && lit.Type == nil {
			elided[lit] = typ
		}
	}
	ast.Inspect(s.ast, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok {
			return true
		}
		typ := lit.Type
		if typ == nil {
			typ = elided[lit] // 外层的字面量先走到，已经记下了
		}
		fields, key, elem := literalType(typ)
		for _, e := range lit.Elts {
			kv, ok := e.(*ast.KeyValueExpr)
			if !ok {
				inherit(e, elem)
				continue
			}
			inherit(kv.Key, key)
			inherit(kv.Value, elem)
			if id, ok := kv.Key.(*ast.Ident); ok {
				if fields {
					s.fields[id] = true
				} else if id.Obj == nil {
					s.free[id] = true
				}
			}
		}
		return true
	})
	return s, nil
}

// literalType 看复合字面量的类型 t 是怎么写的：是 map、数组、切片时 fields 为 false，key、elem 是 key 和元素的类型
// （数组、切片没有 key 的类型）；其余的 fields 为 true，字面量里的 key 是字段名。声明在本文件里的类型查到它的定义为止；
// 类型在别的文件、别的包里时查不到，当成结构体。
func literalType(t ast.Expr) (fields bool, key, elem ast.Expr) {
	for range 16 { // 类型的定义互相引用时不一直查下去
		switch x := t.(type) {
		case *ast.ParenExpr:
			t = x.X
		case *ast.StarExpr: // 省略了类型的元素，类型可以是指针：[]*T{{}}
			t = x.X
		case *ast.IndexExpr:
			t = x.X
		case *ast.IndexListExpr:
			t = x.X
		case *ast.Ident:
			if x.Obj == nil {
				return true, nil, nil
			}
			spec, ok := x.Obj.Decl.(*ast.TypeSpec)
			if !ok {
				return true, nil, nil
			}
			t = spec.Type
		case *ast.ArrayType:
			return false, nil, x.Elt
		case *ast.MapType:
			return false, x.Key, x.Value
		default:
			return true, nil, nil
		}
	}
	return true, nil, nil
}

// packageNames 返回 file 的导入：文件里用的包名 → 路径，不含 _ 和 . 导入。没有别名时包名按路径猜：
// 取最后一段，最后一段是版本号时取前一段（chi/v5 是 chi）。goFile.imports 不看版本号。
func packageNames(file *ast.File) map[string]string {
	names := map[string]string{}
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			continue // 解析通过的源码里不会有
		}
		name := path.Base(p)
		if dir := path.Dir(p); isMajorVersion(name) && dir != "." {
			name = path.Base(dir)
		}
		if spec.Name != nil {
			name = spec.Name.Name
		}
		if name != "_" && name != "." {
			names[name] = p
		}
	}
	return names
}

// isMajorVersion 报告 s 是不是导入路径末尾的版本号：v 加数字，如 v2、v5。
func isMajorVersion(s string) bool {
	if len(s) < 2 || s[0] != 'v' {
		return false
	}
	for _, c := range []byte(s[1:]) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// offset 返回位置 p 在 s.src 里的偏移量。
func (s *scopedFile) offset(p token.Pos) int { return s.fset.Position(p).Offset }

// packageLevel 报告标识符 id 指的是不是本包的包级名字：声明它的地方、引用它的地方都算，名字声明在同一个包别的文件里也算。
// 字段名、方法名、选择器 x.Name 里的 Name、被局部变量和参数遮住的同名标识符不算。
func (s *scopedFile) packageLevel(id *ast.Ident) bool {
	if s.fields[id] {
		return false
	}
	if id.Obj != nil {
		return id.Obj == s.ast.Scope.Lookup(id.Name)
	}
	_, imported := s.imports[id.Name]
	return s.free[id] && !imported
}

// importPath 返回标识符 id 指的那个导入的路径；id 指的不是导入的包（比如是同名的局部变量）时返回空。
func (s *scopedFile) importPath(id *ast.Ident) string {
	if id.Obj != nil || !s.free[id] {
		return ""
	}
	return s.imports[id.Name]
}

// importRefs 把节点 n 用到的导入路径记进 into。
func (s *scopedFile) importRefs(n ast.Node, into map[string]bool) {
	ast.Inspect(n, func(n ast.Node) bool {
		if sel, ok := n.(*ast.SelectorExpr); ok {
			if id, ok := sel.X.(*ast.Ident); ok {
				if p := s.importPath(id); p != "" {
					into[p] = true
				}
			}
		}
		return true
	})
}

// textEdit 是把一段文字的 [start, end) 换成 text。
type textEdit struct {
	start, end int
	text       string
}

// applyEdits 返回在 src 里做完 edits 之后的内容。和前面的修改重叠的那一处不做：
// 重叠只出现在同一个地方按两条规则都要改的时候，两处改的是一样的。
func applyEdits(src []byte, edits []textEdit) []byte {
	slices.SortStableFunc(edits, func(a, b textEdit) int { return a.start - b.start })
	var out bytes.Buffer
	last := 0
	for _, e := range edits {
		if e.start < last {
			continue
		}
		out.Write(src[last:e.start])
		out.WriteString(e.text)
		last = e.end
	}
	out.Write(src[last:])
	return out.Bytes()
}

// identRenames 是对一个文件做的改名。
type identRenames struct {
	own      map[string]string            // 本包的包级名字 → 新名字
	imported map[string]map[string]string // 导入路径 → 那个包的导出名字 → 新名字
	prose    []string                     // own 里可以在注释正文里整词替换的名字
}

// rename 返回按 r 改名之后的源码，已经 gofmt。
//
// 代码里：own 里的包级名字，声明它的地方和引用它的地方都改，包括方法的接收者、类型表达式、复合字面量的类型；
// 名字声明在同一个包别的文件里时，这个文件里的引用照样改。x.Name 的 x 是导入的包、路径和 Name 在 imported 里时改 Name。
// 不改的：别的选择器 x.Name 里的 Name、结构体的字段名、结构体字面量里的 key、方法名、被局部变量和参数遮住的同名标识符。
// 嵌入的类型改了名，用字段名引用它的地方（x.T）不会跟着改；字面量的类型声明在别的文件里又是 map、数组时，
// 它的 key 被当成字段名不改（见 literalType）。
//
// 注释里：声明的文档注释以它的名字开头时跟着改；prose 里的名字整词出现时改；“包名.名字”按 imported 改，
// 包名是文件里导入时用的那个。
func (f *goFile) rename(r identRenames) ([]byte, error) {
	s, err := scopeFile(f.name, f.src)
	if err != nil {
		return nil, err
	}
	var edits []textEdit
	swap := func(id *ast.Ident, to string) {
		at := s.offset(id.Pos())
		edits = append(edits, textEdit{at, at + len(id.Name), to})
	}
	ast.Inspect(s.ast, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			if x, ok := n.X.(*ast.Ident); ok {
				if to, ok := r.imported[s.importPath(x)][n.Sel.Name]; ok {
					swap(n.Sel, to)
				}
			}
		case *ast.Ident:
			if to, ok := r.own[n.Name]; ok && s.packageLevel(n) {
				swap(n, to)
			}
		}
		return true
	})
	edits = append(edits, s.commentEdits(r)...)
	out, err := format.Source(applyEdits(s.src, edits))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.name, err)
	}
	return out, nil
}

// commentEdits 返回按 r 改名时对注释做的修改，规则见 rename。
func (s *scopedFile) commentEdits(r identRenames) []textEdit {
	var edits []textEdit

	// 文档注释开头的名字
	doc := func(g *ast.CommentGroup, name string) {
		to, ok := r.own[name]
		if !ok || g == nil {
			return
		}
		text := g.List[0].Text
		at := 2 // 跳过 // 或 /*
		for at < len(text) && (text[at] == ' ' || text[at] == '\t') {
			at++
		}
		if end := at + len(name); strings.HasPrefix(text[at:], name) && (end == len(text) || !isWordByte(text[end])) {
			start := s.offset(g.List[0].Slash) + at
			edits = append(edits, textEdit{start, start + len(name), to})
		}
	}
	for _, d := range s.ast.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if d.Recv == nil { // 方法名不改
				doc(d.Doc, d.Name.Name)
			}
		case *ast.GenDecl:
			for _, spec := range d.Specs {
				for _, name := range specNames(spec) {
					doc(d.Doc, name)
					doc(specDoc(spec), name)
				}
			}
		}
	}

	// 正文里的名字：整词出现的 from 换成 to
	type swap struct{ from, to string }
	var swaps []swap
	for _, name := range r.prose {
		if to, ok := r.own[name]; ok {
			swaps = append(swaps, swap{name, to})
		}
	}
	for _, pkg := range slices.Sorted(maps.Keys(s.imports)) {
		names := r.imported[s.imports[pkg]]
		for _, name := range slices.Sorted(maps.Keys(names)) {
			swaps = append(swaps, swap{pkg + "." + name, pkg + "." + names[name]})
		}
	}
	for _, g := range s.ast.Comments {
		for _, c := range g.List {
			base := s.offset(c.Slash)
			for _, sw := range swaps {
				for _, i := range wordIndexes(c.Text, sw.from) {
					edits = append(edits, textEdit{base + i, base + i + len(sw.from), sw.to})
				}
			}
		}
	}
	return edits
}

// specDoc 返回声明里的一项 spec 自己的文档注释，没有时是 nil。
func specDoc(spec ast.Spec) *ast.CommentGroup {
	switch spec := spec.(type) {
	case *ast.TypeSpec:
		return spec.Doc
	case *ast.ValueSpec:
		return spec.Doc
	case *ast.ImportSpec:
		return spec.Doc
	}
	return nil
}

// isWordByte 报告 b 是不是 ASCII 字母、数字或下划线。
func isWordByte(b byte) bool {
	return b == '_' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z'
}

// wordIndexes 返回 text 里整词出现的 word 的偏移量：前后都不是 ASCII 字母、数字、下划线，前面也不是 "."
// （x.word 是别的东西的字段、方法或者别的包的名字）。
func wordIndexes(text, word string) []int {
	if word == "" {
		return nil
	}
	var at []int
	for from := 0; ; {
		i := strings.Index(text[from:], word)
		if i < 0 {
			return at
		}
		i += from
		from = i + len(word)
		before := i == 0 || !isWordByte(text[i-1]) && text[i-1] != '.'
		after := from == len(text) || !isWordByte(text[from])
		if before && after {
			at = append(at, i)
		}
	}
}

// without 返回删掉 names 里的包级声明（连同文档注释）之后的源码，因此用不到的导入一起去掉，已经 gofmt。
// 名字的写法同 declNames，文件里没有的名字不管。只删列出的：删类型不带上它的方法。
// 一个 const (...)、var (...) 块里只删其中几个名字时只删那几行，块删空了连块一起删。
// 导入只去掉被删的声明用到、剩下的代码用不到的，别的导入不动；不属于任何声明的注释留着。
// 删掉会改变留下的名字时返回错误，见 listedSpecs。
func (f *goFile) without(names []string) ([]byte, error) {
	s, err := scopeFile(f.name, f.src)
	if err != nil {
		return nil, err
	}
	listed := func(name string) bool { return slices.Contains(names, name) }
	var cuts []textEdit
	used := map[string]bool{} // 被删的声明用到的导入路径
	for _, d := range s.ast.Decls {
		switch d := d.(type) {
		case *ast.FuncDecl:
			if slices.ContainsFunc(declNames(d), listed) {
				cuts = append(cuts, s.lines(declStart(d), d.End()))
				s.importRefs(d, used)
			}
		case *ast.GenDecl:
			if d.Tok == token.IMPORT {
				continue
			}
			specs, err := s.listedSpecs(d, listed)
			if err != nil {
				return nil, err
			}
			cuts = append(cuts, s.cutSpecs(d, specs)...)
			for _, spec := range specs {
				s.importRefs(spec, used)
			}
		}
	}

	// 删完再解析一遍，看剩下的代码还用哪些导入
	rest, err := scopeFile(f.name, applyEdits(s.src, cuts))
	if err != nil {
		return nil, err
	}
	still := map[string]bool{}
	rest.importRefs(rest.ast, still)
	cuts = nil
	for _, d := range rest.ast.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.IMPORT {
			continue
		}
		var unused []ast.Spec
		for _, spec := range g.Specs {
			imp := spec.(*ast.ImportSpec)
			if imp.Name != nil && (imp.Name.Name == "_" || imp.Name.Name == ".") {
				continue
			}
			if p, err := strconv.Unquote(imp.Path.Value); err == nil && used[p] && !still[p] {
				unused = append(unused, spec)
			}
		}
		cuts = append(cuts, rest.cutSpecs(g, unused)...)
	}
	out, err := format.Source(applyEdits(rest.src, cuts))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", f.name, err)
	}
	return out, nil
}

// listedSpecs 返回声明 d 里名字被 listed 选中的那些项。删掉会改变留下的名字时返回错误：一项声明了几个名字
// （var a, b = 1, 2）却只选中一部分；或者常量块里有省略了表达式的项（iota 那种写法），却只选中块里的一部分。
func (s *scopedFile) listedSpecs(d *ast.GenDecl, listed func(string) bool) ([]ast.Spec, error) {
	var specs []ast.Spec
	repeats := false // 常量块里有省略了表达式的项
	for _, spec := range d.Specs {
		if v, ok := spec.(*ast.ValueSpec); ok && d.Tok == token.CONST && len(v.Values) == 0 {
			repeats = true
		}
		names := specNames(spec)
		var hit []string
		for _, name := range names {
			if listed(name) {
				hit = append(hit, name)
			}
		}
		switch {
		case len(hit) == 0:
		case len(hit) < len(names):
			return nil, fmt.Errorf("%s: cannot remove %s without the names declared with it", s.name, strings.Join(hit, ", "))
		default:
			specs = append(specs, spec)
		}
	}
	if repeats && len(specs) > 0 && len(specs) < len(d.Specs) {
		return nil, fmt.Errorf("%s: cannot remove %s from a constant block that repeats an expression", s.name, strings.Join(specNames(specs[0]), ", "))
	}
	return specs, nil
}

// cutSpecs 返回从声明 d 里删掉 specs 这几项要去掉的范围：全删时连 d 的文档注释和括号一起去掉。
func (s *scopedFile) cutSpecs(d *ast.GenDecl, specs []ast.Spec) []textEdit {
	if len(specs) == 0 {
		return nil
	}
	if len(specs) == len(d.Specs) {
		return []textEdit{s.lines(declStart(d), d.End())}
	}
	cuts := make([]textEdit, len(specs))
	for i, spec := range specs {
		start := spec.Pos()
		if doc := specDoc(spec); doc != nil {
			start = doc.Pos()
		}
		cuts[i] = s.lines(start, spec.End())
	}
	return cuts
}

// lines 返回删掉 [start, end) 要去掉的范围：前面只有缩进时从行首起，同一行后面的 // 注释和换行一起去掉。
func (s *scopedFile) lines(start, end token.Pos) textEdit {
	from, to := s.offset(start), s.offset(end)
	i := from
	for i > 0 && (s.src[i-1] == ' ' || s.src[i-1] == '\t') {
		i--
	}
	if i == 0 || s.src[i-1] == '\n' {
		from = i
	}
	j := to
	for j < len(s.src) && (s.src[j] == ' ' || s.src[j] == '\t') {
		j++
	}
	if bytes.HasPrefix(s.src[j:], []byte("//")) {
		if nl := bytes.IndexByte(s.src[j:], '\n'); nl >= 0 {
			j += nl
		} else {
			j = len(s.src)
		}
	}
	if j == len(s.src) || s.src[j] == '\n' {
		to = min(j+1, len(s.src))
	}
	return textEdit{from, to, ""}
}
