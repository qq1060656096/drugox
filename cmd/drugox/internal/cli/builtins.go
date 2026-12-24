package cli

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/templates"
)

// builtinCommands 是应用的自带命令：app.Command 挂的顶层命令和 cobra 的 completion，也是 app.Options.BuiltinCommands
// 和 drugox new --commands 能写的名字，按这个顺序写进 main.go。和 app 里的一致，TestBuiltinCommandNames 检查。
var builtinCommands = []string{"serve", "lang", "config", "module", "route", "job", "migrate", "queue", "version", "completion"}

// allCommandsTag 是挂上全部自带命令的构建标签：带它编译时 app 不管 Options.BuiltinCommands。
const allCommandsTag = "drugox_app_all_commands"

// errInvalidCommands 表示 drugox new 的 --commands、--no-commands 写得不对。
var errInvalidCommands = errors.New("invalid --commands")

// resolveCommands 检查 drugox new 的 --commands（names，set 表示命令行写了它）和 --no-commands（none），
// 返回发布的程序要挂的自带命令，按 builtinCommands 的顺序：两个都没写时返回 nil，表示全部挂上；--no-commands 时是空切片。
// p 是项目的 profile：只有空项目 empty 能选自带命令，别的 profile 挂哪些已经写在各自的 main.go 里，不能和这两个参数一起用。
func resolveCommands(ctx context.Context, names []string, set, none bool, p profile) ([]string, error) {
	switch {
	case set && none:
		return nil, clilang.WrapError(mlang.T(ctx, "--commands and --no-commands cannot be used together"), errInvalidCommands)
	case !set && !none:
		return nil, nil
	case len(p.Modules) > 0:
		return nil, clilang.WrapError(mlang.T(ctx, "--profile {{.Name}} cannot be used with --commands or --no-commands: only the empty profile can choose its built-in commands",
			map[string]any{"Name": p.Name}), errInvalidCommands)
	case none:
		return []string{}, nil
	case len(names) == 0:
		return nil, clilang.WrapError(mlang.T(ctx, "--commands needs at least one built-in command; use --no-commands for none"), errInvalidCommands)
	}
	for i, n := range names {
		if !slices.Contains(builtinCommands, n) {
			return nil, clilang.WrapError(mlang.T(ctx, `unknown built-in command "{{.Name}}" in --commands; choose from {{.Names}}`,
				map[string]any{"Name": n, "Names": strings.Join(builtinCommands, ", ")}), errInvalidCommands)
		}
		if slices.Contains(names[:i], n) {
			return nil, clilang.WrapError(mlang.T(ctx, `--commands lists "{{.Name}}" twice`, map[string]any{"Name": n}), errInvalidCommands)
		}
	}
	var out []string
	for _, n := range builtinCommands {
		if slices.Contains(names, n) {
			out = append(out, n)
		}
	}
	return out, nil
}

// commandList 返回给人看的自带命令列表：逗号分隔，空时是 none。
func commandList(names []string) string {
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

// setBuiltinCommands 返回在 main.go 的源码 src 里加上 BuiltinCommands 字段之后的源码：加在唯一的
// app.Options{... Modules: ...} 的末尾，值是 names（为空时是空切片），上面带一行说明，再用 gofmt 格式化。
// 找不到这样的 Options 或者已经有 BuiltinCommands 时返回错误。
func setBuiltinCommands(src []byte, names []string) ([]byte, error) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, "main.go", src, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil {
		return nil, err
	}
	appName, _, err := importNames(file)
	if err != nil {
		return nil, err
	}
	opts, err := optionsLiteral(file, appName)
	if err != nil {
		return nil, err
	}
	if keyValue(opts, "BuiltinCommands") != nil {
		return nil, fmt.Errorf("%s.Options already has BuiltinCommands", appName)
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = strconv.Quote(n)
	}
	var text strings.Builder
	rbrace := fset.Position(opts.Rbrace).Offset
	if n := len(opts.Elts); n > 0 && !strings.Contains(string(src[fset.Position(opts.Elts[n-1].End()).Offset:rbrace]), ",") {
		text.WriteString(",")
	}
	if !strings.HasSuffix(strings.TrimRight(string(src[:rbrace]), " \t"), "\n") {
		text.WriteString("\n")
	}
	if len(names) == 0 {
		text.WriteString("// 发布的程序不挂自带命令；make init 等开发、运维用的目标带 -tags " + allCommandsTag + " 编译，挂上全部\n")
	} else {
		text.WriteString("// 发布的程序只挂这些自带命令；make init 等开发、运维用的目标带 -tags " + allCommandsTag + " 编译，挂上全部\n")
	}
	text.WriteString("BuiltinCommands: []string{" + strings.Join(quoted, ", ") + "},\n")
	out := slices.Insert(slices.Clone(src), rbrace, []byte(text.String())...)
	return format.Source(out)
}

// optionsLiteral 返回 file 里唯一的带 Modules: []<appName>.Module{...} 的 <appName>.Options{...}。
// 找不到或者找到多个时返回包装 errCannotRegister 的错误。
func optionsLiteral(file *ast.File, appName string) (*ast.CompositeLit, error) {
	var found []*ast.CompositeLit
	ast.Inspect(file, func(n ast.Node) bool {
		opts, ok := n.(*ast.CompositeLit)
		if ok && isAppSelector(opts.Type, appName, "Options") && modulesValue(opts, appName) != nil {
			found = append(found, opts)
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

// modulesValue 返回 Options 字面量 opts 里 Modules 的值 []<appName>.Module{...}，没有时返回 nil。
func modulesValue(opts *ast.CompositeLit, appName string) *ast.CompositeLit {
	kv := keyValue(opts, "Modules")
	if kv == nil {
		return nil
	}
	lit, ok := kv.Value.(*ast.CompositeLit)
	if !ok {
		return nil
	}
	if at, ok := lit.Type.(*ast.ArrayType); ok && at.Len == nil && isAppSelector(at.Elt, appName, "Module") {
		return lit
	}
	return nil
}

// keyValue 返回结构体字面量 lit 里字段 key 的那一项，没有时返回 nil。
func keyValue(lit *ast.CompositeLit, key string) *ast.KeyValueExpr {
	for _, elt := range lit.Elts {
		if kv, ok := elt.(*ast.KeyValueExpr); ok {
			if id, ok := kv.Key.(*ast.Ident); ok && id.Name == key {
				return kv
			}
		}
	}
	return nil
}

// isAppSelector 报告 e 是不是 <appName>.<sel>。
func isAppSelector(e ast.Expr, appName, sel string) bool {
	s, ok := e.(*ast.SelectorExpr)
	if !ok || s.Sel.Name != sel {
		return false
	}
	x, ok := s.X.(*ast.Ident)
	return ok && x.Name == appName
}

// projectCommands 读项目 root 里 cmd/app/main.go 的 BuiltinCommands，返回发布的程序挂的自带命令。
// filtered 为 false 表示全部挂上：没写 BuiltinCommands、读不了 main.go，或者值不是字符串字面量组成的 []string{...}。
func projectCommands(root string) (names []string, filtered bool) {
	src, err := os.ReadFile(filepath.Join(root, templates.MainFile))
	if err != nil {
		return nil, false
	}
	return readBuiltinCommands(src)
}

// readBuiltinCommands 返回 main.go 的源码 src 里 BuiltinCommands 的值，规则同 projectCommands。
func readBuiltinCommands(src []byte) (names []string, filtered bool) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", src, parser.SkipObjectResolution)
	if err != nil {
		return nil, false
	}
	appName, _, err := importNames(file)
	if err != nil {
		return nil, false
	}
	opts, err := optionsLiteral(file, appName)
	if err != nil {
		return nil, false
	}
	kv := keyValue(opts, "BuiltinCommands")
	if kv == nil {
		return nil, false
	}
	lit, ok := kv.Value.(*ast.CompositeLit)
	if !ok {
		return nil, false
	}
	if at, ok := lit.Type.(*ast.ArrayType); !ok || at.Len != nil || !isIdent(at.Elt, "string") {
		return nil, false
	}
	names = []string{}
	for _, e := range lit.Elts {
		b, ok := e.(*ast.BasicLit)
		if !ok || b.Kind != token.STRING {
			return nil, false
		}
		n, err := strconv.Unquote(b.Value)
		if err != nil {
			return nil, false
		}
		names = append(names, n)
	}
	return names, true
}

// isIdent 报告 e 是不是标识符 name。
func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}
