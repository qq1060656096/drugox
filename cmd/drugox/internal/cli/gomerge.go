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
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				names = append(names, spec.Name.Name)
			case *ast.ValueSpec:
				for _, n := range spec.Names {
					names = append(names, n.Name)
				}
			}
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
