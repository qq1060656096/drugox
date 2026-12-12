package extract

import (
	"cmp"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
)

// Message 是从源码里提取出的一条可翻译文本。
type Message struct {
	// ID 是消息 ID，和 mlang 包的规则一致：T 是原文，TC 是语境 + mlang.ContextSeparator + 原文，
	// FormatPlural 是复数原文。
	ID string
	// Context 是 TC 的语境，T 和 FormatPlural 为空。
	Context string
	// One 是 FormatPlural 的单数原文，不为空表示这是一条复数消息。
	One string
	// Other 是原文（T、TC）或复数原文（FormatPlural）。
	Other string
	// Positions 是这条文本在源码里出现的所有位置。
	Positions []token.Position
}

// Warning 是扫描时发现的无法提取的调用：原文或语境不是字符串字面量，或者原文为空。
type Warning struct {
	Pos token.Position
	Msg string
}

// String 返回 "文件:行:列: 说明" 形式的警告。
func (w Warning) String() string {
	return w.Pos.String() + ": " + w.Msg
}

// params 是要识别的方法名和它的参数名，空名字的参数不提取。
var params = map[string][]string{
	"T":            {"", "text"},
	"TC":           {"", "msgctx", "text"},
	"FormatPlural": {"", "", "one", "other"},
}

// Scan 递归扫描 root 下的 .go 文件（跳过 vendor、testdata、以 . 或 _ 开头的目录，
// 以及 _test.go 和以 . 或 _ 开头的文件），提取 T、TC、FormatPlural 调用里的原文，
// 同一 ID 合并 Positions。结果按 ID 排序；警告按文件和出现的顺序排列。
// 文件有语法错误时返回错误。
func Scan(root string) ([]Message, []Warning, error) {
	s := &scanner{fset: token.NewFileSet(), byID: make(map[string]*Message)}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && (name == "vendor" || name == "testdata" || hidden(name)) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") || hidden(name) {
			return nil
		}
		f, err := parser.ParseFile(s.fset, path, nil, parser.SkipObjectResolution)
		if err != nil {
			return err
		}
		ast.Inspect(f, s.inspect)
		return nil
	})
	if err != nil {
		return nil, nil, fmt.Errorf("extract: %w", err)
	}

	msgs := make([]Message, 0, len(s.byID))
	for _, m := range s.byID {
		msgs = append(msgs, *m)
	}
	slices.SortFunc(msgs, func(a, b Message) int { return cmp.Compare(a.ID, b.ID) })
	return msgs, s.warnings, nil
}

// hidden 报告文件或目录名是否以 . 或 _ 开头，go 命令同样会忽略它们。
func hidden(name string) bool {
	return strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")
}

// scanner 保存一次 Scan 的中间结果。
type scanner struct {
	fset     *token.FileSet
	byID     map[string]*Message
	warnings []Warning
}

// inspect 是 ast.Inspect 的回调：识别 x.T、x.TC、x.FormatPlural 调用并提取原文。
func (s *scanner) inspect(n ast.Node) bool {
	call, ok := n.(*ast.CallExpr)
	if !ok {
		return true
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return true
	}
	names, ok := params[sel.Sel.Name]
	// 参数不够的不是 mlang 的调用（比如 testify 的 suite.T()），直接跳过
	if !ok || len(call.Args) < len(names) {
		return true
	}

	fun := types.ExprString(call.Fun)
	args := make(map[string]string, 2)
	for i, name := range names {
		if name == "" {
			continue
		}
		v, ok := stringValue(call.Args[i])
		switch {
		case !ok:
			s.warn(call.Args[i].Pos(), fmt.Sprintf("%s: %s is not a string literal", fun, name))
			return true
		case v == "" && (name == "text" || name == "other"):
			s.warn(call.Args[i].Pos(), fmt.Sprintf("%s: %s is empty", fun, name))
			return true
		}
		args[name] = v
	}

	m := Message{Positions: []token.Position{s.fset.Position(sel.Sel.Pos())}}
	switch sel.Sel.Name {
	case "T":
		m.ID, m.Other = args["text"], args["text"]
	case "TC":
		m.Context, m.Other = args["msgctx"], args["text"]
		m.ID = m.Context + mlang.ContextSeparator + m.Other
	case "FormatPlural":
		m.ID, m.One, m.Other = args["other"], args["one"], args["other"]
	}
	s.add(m)
	return true
}

// add 记录一条消息，ID 已经存在时合并位置；同一原文既用于 T 又用于 FormatPlural 时按复数处理。
func (s *scanner) add(m Message) {
	old, ok := s.byID[m.ID]
	if !ok {
		s.byID[m.ID] = &m
		return
	}
	old.Positions = append(old.Positions, m.Positions...)
	if old.One == "" {
		old.One = m.One
	}
}

// warn 记录一条位于 pos 的警告。
func (s *scanner) warn(pos token.Pos, msg string) {
	s.warnings = append(s.warnings, Warning{Pos: s.fset.Position(pos), Msg: msg})
}

// stringValue 返回字符串字面量（含反引号字符串、括号和用 + 拼接的字面量）的值，
// e 不是这样的表达式时返回 false。
func stringValue(e ast.Expr) (string, bool) {
	switch e := e.(type) {
	case *ast.BasicLit:
		if e.Kind != token.STRING {
			return "", false
		}
		s, err := strconv.Unquote(e.Value)
		return s, err == nil
	case *ast.ParenExpr:
		return stringValue(e.X)
	case *ast.BinaryExpr:
		if e.Op != token.ADD {
			return "", false
		}
		x, ok := stringValue(e.X)
		if !ok {
			return "", false
		}
		y, ok := stringValue(e.Y)
		return x + y, ok
	}
	return "", false
}
