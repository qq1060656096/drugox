package cli

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"path"
	"slices"
	"strconv"
	"strings"
)

// appImport 是 drugox 的 app 包，main.go 用它的 Options 注册模块。
const appImport = drugoxPath + "/app"

// errCannotRegister 表示没法在 main.go 里自动注册模块，要手工注册。
var errCannotRegister = errors.New("cannot register the module automatically")

// registration 是在 main.go 里注册一个模块要加的导入和 Modules 元素。
type registration struct {
	// Import 是模块包的导入路径，包名是路径的最后一段。
	Import string
	// Expr 是 app.Options 的 Modules 里的元素，如 product.Module()。
	Expr string
}

// register 返回在 main.go 的源码 src 里加上 regs 之后的源码：每个模块加一行导入，在唯一的
// app.Options{Modules: []app.Module{...}} 的末尾加一个元素。只插入文字，再用 gofmt 格式化，
// 原有的代码和注释不变。找不到或者找到多个 Modules、导入路径已经存在、包名和已有的导入重名时
// 返回包装 errCannotRegister 的错误，说明原因。
func register(src []byte, regs []registration) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCannotRegister, err)
	}
	appName, names, err := importNames(file)
	if err != nil {
		return nil, err
	}
	for _, reg := range regs {
		name := path.Base(reg.Import)
		if _, ok := names[reg.Import]; ok {
			return nil, fmt.Errorf("%w: %s is already imported", errCannotRegister, reg.Import)
		}
		for p, n := range names {
			if n == name {
				return nil, fmt.Errorf("%w: package name %s is already used by the import of %s", errCannotRegister, name, p)
			}
		}
		names[reg.Import] = name
	}
	lit, err := modulesLiteral(file, appName)
	if err != nil {
		return nil, err
	}

	type edit struct {
		at   int
		text string
	}
	var edits []edit
	// Modules 的元素：最后一个元素后面没有逗号时（写在一行里）先补上；右花括号不在行首时先换行
	rbrace := fset.Position(lit.Rbrace).Offset
	var elems strings.Builder
	if n := len(lit.Elts); n > 0 {
		between := src[fset.Position(lit.Elts[n-1].End()).Offset:rbrace]
		if !strings.Contains(string(between), ",") {
			elems.WriteString(",")
		}
	}
	if !strings.HasSuffix(strings.TrimRight(string(src[:rbrace]), " \t"), "\n") {
		elems.WriteString("\n")
	}
	for _, reg := range regs {
		elems.WriteString(reg.Expr + ",\n")
	}
	edits = append(edits, edit{rbrace, elems.String()})
	// 导入：加在最后一个带括号的 import 块的末尾，没有时在最后一个 import 声明后面另起一个
	var imports strings.Builder
	block := lastImportBlock(file)
	if block != nil && block.Rparen.IsValid() {
		at := fset.Position(block.Rparen).Offset
		if !strings.HasSuffix(strings.TrimRight(string(src[:at]), " \t"), "\n") {
			imports.WriteString("\n")
		}
		for _, reg := range regs {
			imports.WriteString("\t" + strconv.Quote(reg.Import) + "\n")
		}
		edits = append(edits, edit{at, imports.String()})
	} else {
		at := fset.Position(file.Name.End()).Offset
		if block != nil {
			at = fset.Position(block.End()).Offset
		}
		imports.WriteString("\n\nimport (\n")
		for _, reg := range regs {
			imports.WriteString("\t" + strconv.Quote(reg.Import) + "\n")
		}
		imports.WriteString(")\n")
		edits = append(edits, edit{at, imports.String()})
	}

	// 从后往前插入，前面的偏移量不变
	slices.SortFunc(edits, func(a, b edit) int { return b.at - a.at })
	out := slices.Clone(src)
	for _, e := range edits {
		out = slices.Insert(out, e.at, []byte(e.text)...)
	}
	formatted, err := format.Source(out)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errCannotRegister, err)
	}
	return formatted, nil
}

// importNames 返回 file 里 drugox app 包的名字，以及每个导入路径在文件里的包名（没有别名时是路径的最后一段）。
func importNames(file *ast.File) (appName string, names map[string]string, err error) {
	names = make(map[string]string, len(file.Imports))
	for _, spec := range file.Imports {
		p, err := strconv.Unquote(spec.Path.Value)
		if err != nil {
			return "", nil, fmt.Errorf("%w: %w", errCannotRegister, err)
		}
		name := path.Base(p)
		if spec.Name != nil {
			name = spec.Name.Name
		}
		names[p] = name
		if p == appImport {
			appName = name
		}
	}
	if appName == "" || appName == "_" || appName == "." {
		return "", nil, fmt.Errorf("%w: %s is not imported by name", errCannotRegister, appImport)
	}
	return appName, names, nil
}

// modulesLiteral 返回 file 里唯一的 <appName>.Options{... Modules: []<appName>.Module{...} ...} 中 Modules 的值。
func modulesLiteral(file *ast.File, appName string) (*ast.CompositeLit, error) {
	isApp := func(e ast.Expr, sel string) bool {
		s, ok := e.(*ast.SelectorExpr)
		if !ok || s.Sel.Name != sel {
			return false
		}
		x, ok := s.X.(*ast.Ident)
		return ok && x.Name == appName
	}
	var found []*ast.CompositeLit
	ast.Inspect(file, func(n ast.Node) bool {
		opts, ok := n.(*ast.CompositeLit)
		if !ok || !isApp(opts.Type, "Options") {
			return true
		}
		for _, elt := range opts.Elts {
			kv, ok := elt.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Modules" {
				continue
			}
			if lit, ok := kv.Value.(*ast.CompositeLit); ok {
				if at, ok := lit.Type.(*ast.ArrayType); ok && at.Len == nil && isApp(at.Elt, "Module") {
					found = append(found, lit)
				}
			}
		}
		return true
	})
	switch len(found) {
	case 0:
		return nil, fmt.Errorf("%w: no Modules: []%s.Module{...} in %s.Options", errCannotRegister, appName, appName)
	case 1:
		return found[0], nil
	}
	return nil, fmt.Errorf("%w: %d %s.Options with Modules", errCannotRegister, len(found), appName)
}

// lastImportBlock 返回 file 里最后一个 import 声明，没有时返回 nil。
func lastImportBlock(file *ast.File) *ast.GenDecl {
	var last *ast.GenDecl
	for _, d := range file.Decls {
		if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.IMPORT {
			last = g
		}
	}
	return last
}
