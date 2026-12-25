package cli

import (
	"bytes"
	"errors"
	"fmt"
	"go/ast"
	"go/token"
	"path"
	"strings"
)

// 这个文件把新资源接进已有模块的 module.go：声明 service 变量、在 Boot 里创建它、在 Routes 和 Commands 里注册，共四处。
// 只插入文字，原有的代码不改；有一处定不了位置时一处都不加，要加的代码由 lines 给出，照着手工加。

// 模块还没有 Routes、Commands 时，新加的字段用到的第三方包。
const (
	chiImport   = "github.com/go-chi/chi/v5" // chi.Router
	cobraImport = "github.com/spf13/cobra"   // cobra.Command
)

// resourceNames 是要加的资源和它所在的模块的名字。
type resourceNames struct {
	module string // 模块名，如 order
	forms         // 资源的单复数，如 order_item、order_items
}

// resourceRegistration 是把一个资源接进模块的 module.go 要加的代码。
type resourceRegistration struct {
	http  bool           // 接 HTTP 接口
	typ   string         // 资源的类型名，如 OrderItem
	svc   string         // service 变量的名字，如 orderItemSvc
	sites *resourceSites // 从 module.go 读出来的几处，lines 按它写
}

// resourceSites 是 module.go 里接线的几处。读不出来的留着样板的写法，位置是 nil。
type resourceSites struct {
	fn      *ast.FuncDecl     // app.Module{...} 所在的函数
	lit     *ast.CompositeLit // app.Module{...}
	holder  ast.Stmt          // fn 里包含 lit 的最外层语句
	lastVar ast.Stmt          // fn 里最后一条声明 service 变量的 var 语句，没有时为 nil

	ret  ast.Stmt // Boot 最后的 return nil
	data string   // Boot 里取 *data.Data 的表达式：已有的变量，或者 data.NewData(a.DB.MustDefault())

	hasRoutes bool           // app.Module 有 Routes
	routes    *ast.BlockStmt // Routes 的函数体
	router    string         // Routes 的第一个参数的名字

	hasCommands bool              // app.Module 有 Commands
	commands    *ast.CompositeLit // Commands 返回的列表
	lctx        string            // Commands 的第一个参数的名字
}

// newResourceRegistration 算出把资源 n 接进模块的 module.go（文件 f）要加的代码；http 为 false 时不接 HTTP 接口。
// f 的名字要是相对项目根目录的路径（如 internal/module/order/module.go），模块自己的包按它认。
func newResourceRegistration(f *goFile, n resourceNames, http bool) *resourceRegistration {
	r := &resourceRegistration{http: http, typ: camel(n.singular), svc: lowerCamel(n.singular) + "Svc"}
	// 这里不知道项目的 module 路径，模块的 service、data 包按导入路径的结尾认
	var servicePath, dataPath string
	dir := path.Dir(f.name)
	for _, p := range f.imports() {
		switch {
		case strings.HasSuffix(p, "/"+dir+"/service"):
			servicePath = p
		case strings.HasSuffix(p, "/"+dir+"/data"):
			dataPath = p
		}
	}
	r.sites, _ = r.find(f, servicePath, dataPath) // 定不了位置的原因留给 add 说
	return r
}

// varLine 返回声明 service 变量的语句。
func (r *resourceRegistration) varLine() string {
	return "var " + r.svc + " *service." + r.typ + "Service"
}

// bootLine 返回 Boot 里创建 service 的语句，data 是取 *data.Data 的表达式。
func (r *resourceRegistration) bootLine(data string) string {
	return fmt.Sprintf("%s = service.New%sService(biz.New%sUsecase(data.New%sRepo(%s)))", r.svc, r.typ, r.typ, r.typ, data)
}

// routeLine 返回 Routes 里注册路由的语句，router 是路由器的变量名。
func (r *resourceRegistration) routeLine(router string) string {
	return "entry.New" + r.typ + "HTTP(" + r.svc + ").Routes(" + router + ")"
}

// commandItem 返回 Commands 返回的列表里的一项，lctx 是翻译用的 context 的变量名。
func (r *resourceRegistration) commandItem(lctx string) string {
	return fmt.Sprintf("entry.%sCommand(%s, func() *service.%sService { return %s })", r.typ, lctx, r.typ, r.svc)
}

// routesField 返回模块还没有 Routes 时要加的整个字段。
func (r *resourceRegistration) routesField() string {
	return "Routes: func(r chi.Router, _ *app.App) { " + r.routeLine("r") + " }"
}

// commandsField 返回模块还没有 Commands 时要加的整个字段。
func (r *resourceRegistration) commandsField() string {
	return "Commands: func(lctx context.Context, _ *app.App) []*cobra.Command {\n" +
		"\treturn []*cobra.Command{" + r.commandItem("lctx") + "}\n" +
		"}"
}

// find 在 f 里找接线的几处，service、data 包的路径是 servicePath、dataPath（没导入时传空串）。
// 有定不了的位置时返回第一处的原因，其余读得出来的照样填上。
func (r *resourceRegistration) find(f *goFile, servicePath, dataPath string) (*resourceSites, error) {
	s := &resourceSites{data: "data.NewData(a.DB.MustDefault())", router: "r", lctx: "lctx"}
	s.fn, s.lit = moduleLiteral(f)
	if s.lit == nil {
		return s, errors.New("there is not exactly one app.Module{...}")
	}
	var errs []error

	used := false
	ast.Inspect(s.fn, func(n ast.Node) bool {
		if id, ok := n.(*ast.Ident); ok && id.Name == r.svc {
			used = true
		}
		return !used
	})
	if used {
		errs = append(errs, fmt.Errorf("%s is already used in %s", r.svc, s.fn.Name.Name))
	}
	for _, st := range s.fn.Body.List {
		if st.Pos() <= s.lit.Pos() && s.lit.End() <= st.End() {
			s.holder = st
		}
		if servicePath != "" && declaresService(f, st, servicePath) {
			s.lastVar = st
		}
	}

	errs = append(errs, s.readBoot(f, dataPath))
	if r.http {
		errs = append(errs, s.readRoutes())
	}
	errs = append(errs, s.readCommands())
	for _, err := range errs {
		if err != nil {
			return s, err
		}
	}
	return s, nil
}

// declaresService 报告语句 st 是不是声明了 *service.XxxService 变量的 var 语句，service 包的路径是 servicePath。
func declaresService(f *goFile, st ast.Stmt, servicePath string) bool {
	ds, ok := st.(*ast.DeclStmt)
	if !ok {
		return false
	}
	g, ok := ds.Decl.(*ast.GenDecl)
	if !ok || g.Tok != token.VAR {
		return false
	}
	for _, spec := range g.Specs {
		if vs, ok := spec.(*ast.ValueSpec); ok && serviceType(f, vs.Type, servicePath) != "" {
			return true
		}
	}
	return false
}

// readBoot 读 app.Module 的 Boot：最后的 return nil，和 *data.Data 从哪来。
func (s *resourceSites) readBoot(f *goFile, dataPath string) error {
	kv := keyValue(s.lit, "Boot")
	if kv == nil {
		return errors.New("app.Module has no Boot")
	}
	fl, ok := kv.Value.(*ast.FuncLit)
	if !ok {
		return errors.New("Boot is not a function literal")
	}
	a := paramName(fl.Type, 1)
	if a != "" {
		s.data = "data.NewData(" + a + ".DB.MustDefault())"
	}
	d := dataVariable(f, fl.Body, dataPath)
	if d != "" {
		s.data = d
	}
	if n := len(fl.Body.List); n > 0 {
		if ret, ok := fl.Body.List[n-1].(*ast.ReturnStmt); ok && len(ret.Results) == 1 {
			if id, ok := ret.Results[0].(*ast.Ident); ok && id.Name == "nil" {
				s.ret = ret
			}
		}
	}
	switch {
	case s.ret == nil:
		return errors.New("Boot does not end with return nil")
	case d == "" && a == "":
		return errors.New("Boot has no variable that holds data.NewData(...), and its *app.App parameter has no name")
	}
	return nil
}

// dataVariable 返回函数体 body 最外层用 data 包（路径 dataPath）的 NewData 定义的变量的名字，
// 如 d := data.NewData(db) 的 d；没有时返回空串。
func dataVariable(f *goFile, body *ast.BlockStmt, dataPath string) string {
	if dataPath == "" {
		return ""
	}
	imports := f.imports()
	for _, st := range body.List {
		as, ok := st.(*ast.AssignStmt)
		if !ok || as.Tok != token.DEFINE || len(as.Lhs) != 1 || len(as.Rhs) != 1 {
			continue
		}
		id, isIdent := as.Lhs[0].(*ast.Ident)
		call, isCall := as.Rhs[0].(*ast.CallExpr)
		if !isIdent || !isCall || id.Name == "_" {
			continue
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != "NewData" {
			continue
		}
		if x, ok := sel.X.(*ast.Ident); ok && imports[x.Name] == dataPath {
			return id.Name
		}
	}
	return ""
}

// readRoutes 读 app.Module 的 Routes：函数体和路由器的变量名。没有 Routes 不算错，加的时候加整个字段。
func (s *resourceSites) readRoutes() error {
	kv := keyValue(s.lit, "Routes")
	if kv == nil {
		return nil
	}
	s.hasRoutes = true
	fl, ok := kv.Value.(*ast.FuncLit)
	if !ok {
		return errors.New("Routes is not a function literal")
	}
	name := paramName(fl.Type, 0)
	if name == "" {
		return errors.New("the first parameter of Routes has no name")
	}
	s.router, s.routes = name, fl.Body
	return nil
}

// readCommands 读 app.Module 的 Commands：返回的列表和翻译用的 context 的变量名。没有 Commands 不算错，加的时候加整个字段。
func (s *resourceSites) readCommands() error {
	kv := keyValue(s.lit, "Commands")
	if kv == nil {
		return nil
	}
	s.hasCommands = true
	fl, ok := kv.Value.(*ast.FuncLit)
	if !ok {
		return errors.New("Commands is not a function literal")
	}
	name := paramName(fl.Type, 0)
	if name == "" {
		return errors.New("the first parameter of Commands has no name")
	}
	s.lctx = name
	for _, st := range fl.Body.List {
		ret, ok := st.(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			continue
		}
		if list, ok := ret.Results[0].(*ast.CompositeLit); ok {
			if _, ok := list.Type.(*ast.ArrayType); ok {
				s.commands = list
			}
		}
	}
	if s.commands == nil {
		return errors.New("Commands does not return a list literal")
	}
	return nil
}

// paramName 返回函数类型 ft 的第 i 个参数（从 0 起）的名字；没有这个参数、参数没有名字或者名字是 _ 时返回空串。
func paramName(ft *ast.FuncType, i int) string {
	for _, field := range ft.Params.List {
		if len(field.Names) == 0 {
			if i == 0 {
				return ""
			}
			i--
			continue
		}
		for _, name := range field.Names {
			if i == 0 {
				if name.Name == "_" {
					return ""
				}
				return name.Name
			}
			i--
		}
	}
	return ""
}

// lines 返回要加进 module.go 的代码和各自加在哪，一行一个元素，手工加时照着做：
// 每处先是一行以冒号结尾的说明，后面是代码。http 为 false 时没有 Routes 那处。
func (r *resourceRegistration) lines() []string {
	s := r.sites
	fn := "Module"
	if s.fn != nil {
		fn = s.fn.Name.Name
	}
	const inModule = "in app.Module{...}:"

	where := "in " + fn + ", before app.Module{...}:"
	if s.lastVar != nil {
		where = "in " + fn + ", after the service variables:"
	}
	lines := []string{
		where, r.varLine(),
		"in Boot, before the final return nil:", r.bootLine(s.data),
	}
	if r.http {
		if s.hasRoutes {
			lines = append(lines, "in Routes:", r.routeLine(s.router))
		} else {
			lines = append(lines, inModule, r.routesField()+",")
		}
	}
	if s.hasCommands {
		return append(lines, "in the list that Commands returns:", r.commandItem(s.lctx)+",")
	}
	lines = append(lines, inModule)
	return append(lines, strings.Split(r.commandsField()+",", "\n")...)
}

// add 在 e 里加上这些代码，e 是 module.go 的 goEditor，项目的 module 路径是 modulePath，模块目录是 dir（如 internal/module/order）。
// module.go 不是能自动加的写法时返回错误说明原因，这时 e 不能再用。
// 用到的包名已经被别的导入占用时，错误由 e.result 返回。
func (r *resourceRegistration) add(e *goEditor, modulePath, dir string) error {
	f := e.file
	pkg := func(name string) string { return modulePath + "/" + path.Join(dir, name) }
	s, err := r.find(f, pkg("service"), pkg("data"))
	if err != nil {
		return err
	}
	paths := []string{pkg("service"), pkg("biz"), pkg("data"), pkg("entry")}

	// Commands 和要加的字段：appendElement 可能放不进去，先做
	var fields []string
	if r.http && !s.hasRoutes {
		fields = append(fields, r.routesField())
		paths = append(paths, chiImport, appImport)
	}
	if s.hasCommands {
		list := s.commands
		// 列表和左花括号写在一行时拆成每个元素一行
		line := func(p token.Pos) int { return f.fset.Position(p).Line }
		if len(list.Elts) > 0 && line(list.Lbrace) == line(list.Elts[0].Pos()) {
			e.insert(list.Lbrace+1, "\n")
			for i, elt := range list.Elts[1:] {
				if line(list.Elts[i].End()) == line(elt.Pos()) {
					e.insert(elt.Pos(), "\n")
				}
			}
		}
		if err := e.appendElement(list, r.commandItem(s.lctx)); err != nil {
			return err
		}
	} else {
		fields = append(fields, r.commandsField())
		paths = append(paths, "context", cobraImport, appImport)
	}
	if len(fields) > 0 {
		// 两个字段一次加：appendElement 每次都按原来的最后一个元素补逗号
		if err := e.appendElement(s.lit, strings.Join(fields, ",\n")); err != nil {
			return err
		}
	}

	if r.http && s.hasRoutes {
		appendStatement(e, s.routes, r.routeLine(s.router))
	}

	// Boot：赋值放在最后的 return nil 前面
	at := stmtStart(f, s.ret)
	indent, _ := lineIndent(f, at)
	e.insert(at, r.bootLine(s.data)+"\n"+indent)

	// service 变量：接在已有的 service 变量后面，没有时放在 app.Module{...} 那条语句前面
	if s.lastVar != nil {
		indent, _ = lineIndent(f, s.lastVar.Pos())
		e.insert(stmtLineEnd(f, s.lastVar), "\n"+indent+r.varLine(), paths...)
		return nil
	}
	at = stmtStart(f, s.holder)
	indent, _ = lineIndent(f, at)
	e.insert(at, r.varLine()+"\n"+indent, paths...)
	return nil
}

// appendStatement 在函数体 body 的末尾加一条语句 text，独占一行；原来写在一行里的函数体变成多行。
func appendStatement(e *goEditor, body *ast.BlockStmt, text string) {
	f := e.file
	if len(body.List) > 0 && f.fset.Position(body.Lbrace).Line == f.fset.Position(body.Rbrace).Line {
		e.insert(body.Lbrace+1, "\n")
	}
	indent, alone := lineIndent(f, body.Rbrace)
	if !alone { // 右花括号前面还有代码
		e.insert(body.Rbrace, "\n"+text+"\n")
		return
	}
	e.insert(body.Rbrace, "\t"+text+"\n"+indent)
}

// lineIndent 返回位置 p 所在行的缩进；alone 表示这一行里 p 前面只有缩进。
func lineIndent(f *goFile, p token.Pos) (indent string, alone bool) {
	off := f.offset(p)
	line := f.src[bytes.LastIndexByte(f.src[:off], '\n')+1 : off]
	indent = string(line[:len(line)-len(bytes.TrimLeft(line, " \t"))])
	return indent, len(indent) == len(line)
}

// stmtLineEnd 返回语句 st 所在行的行尾，在那里另起一行不会把行尾注释和语句分开；
// st 后面同一行里还有别的代码时返回 st 的末尾。
func stmtLineEnd(f *goFile, st ast.Stmt) token.Pos {
	rest := f.src[f.offset(st.End()):]
	if i := bytes.IndexByte(rest, '\n'); i >= 0 {
		rest = rest[:i]
	}
	if t := bytes.TrimSpace(rest); len(t) == 0 || bytes.HasPrefix(t, []byte("//")) {
		return st.End() + token.Pos(len(rest))
	}
	return st.End()
}

// stmtStart 返回语句 st 的开头；上一行是独占一行的注释时返回那段注释的开头，在那里插入不会把注释和语句分开。
func stmtStart(f *goFile, st ast.Stmt) token.Pos {
	line := f.fset.Position(st.Pos()).Line
	for _, c := range f.ast.Comments {
		if f.fset.Position(c.End()).Line != line-1 {
			continue
		}
		if _, alone := lineIndent(f, c.Pos()); alone {
			return c.Pos()
		}
	}
	return st.Pos()
}
