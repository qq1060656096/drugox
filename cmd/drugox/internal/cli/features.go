package cli

import (
	"bytes"
	"fmt"
	"go/build/constraint"
	"path"
	"slices"
	"strings"

	"github.com/qq1060656096/drugox/templates"
)

// commentPrefixes 是能写功能标记的文件：扩展名 → 行注释的开头。
var commentPrefixes = map[string]string{
	".go":   "//",
	".sql":  "--",
	".toml": "#",
	".yaml": "#",
	".yml":  "#",
}

// featureSet 是生成时打开的可选功能，见 templates.Features。
type featureSet map[string]bool

// newFeatureSet 返回打开了 on 里的功能的 featureSet。
func newFeatureSet(on ...string) featureSet {
	fs := featureSet{}
	for _, f := range templates.Features {
		fs[f] = slices.Contains(on, f)
	}
	return fs
}

// sourceFeatures 是模块样板源码里的功能，见 templates.SourceFeatures：源码里这些功能的代码是打开的，其他功能的代码是注释掉的。
var sourceFeatures = newFeatureSet(templates.SourceFeatures...)

// directive 是一行功能标记：kind 是 file、if、elif、else、end，expr 是条件。
type directive struct {
	kind string
	expr constraint.Expr
}

// parseDirective 解析一行 line：是功能标记时返回它和 true。prefix 是文件的行注释开头，
// 标记写成 <prefix>drugox:<kind> [条件]，prefix 后面可以有一个空格。条件的写法同 //go:build，只能用 templates.Features。
func parseDirective(line, prefix string) (directive, bool, error) {
	rest, ok := strings.CutPrefix(strings.TrimSpace(line), prefix)
	if !ok {
		return directive{}, false, nil
	}
	rest, ok = strings.CutPrefix(strings.TrimPrefix(rest, " "), "drugox:")
	if !ok {
		return directive{}, false, nil
	}
	kind, cond, _ := strings.Cut(rest, " ")
	cond = strings.TrimSpace(cond)
	d := directive{kind: kind}
	switch kind {
	case "file", "if", "elif":
		expr, err := constraint.Parse("//go:build " + cond)
		if err != nil {
			return directive{}, false, fmt.Errorf("invalid condition %q: %w", cond, err)
		}
		var unknown []string
		expr.Eval(func(tag string) bool {
			if !slices.Contains(templates.Features, tag) {
				unknown = append(unknown, tag)
			}
			return false
		})
		if len(unknown) > 0 {
			return directive{}, false, fmt.Errorf("unknown feature %s in %q, available: %s", strings.Join(unknown, ", "), cond, strings.Join(templates.Features, ", "))
		}
		d.expr = expr
	case "else", "end":
		if cond != "" {
			return directive{}, false, fmt.Errorf("drugox:%s takes no condition", kind)
		}
	default:
		return directive{}, false, fmt.Errorf("unknown directive drugox:%s", kind)
	}
	return d, true, nil
}

// eval 求条件 expr 在功能 on 下的值。
func (on featureSet) eval(expr constraint.Expr) bool {
	return expr.Eval(func(tag string) bool { return on[tag] })
}

// applyFeatures 按打开的功能 on 处理文件 name 的内容 data 里的功能标记，规则见 templates 包文档：
// 第一行是 drugox:file 且条件为假时返回 keep 为 false；drugox:if、elif、else、end 之间按条件只留一段，块可以嵌套；
// 源码里注释掉的段（条件在 sourceFeatures 下为假，外层的段注释掉时里面的段也是）去掉每行开头的一层注释符号。
// 标记行本身都去掉。
// 不能写标记的文件、没有标记的文件原样返回。
func applyFeatures(name string, data []byte, on featureSet) (out []byte, keep bool, err error) {
	prefix, ok := commentPrefixes[path.Ext(name)]
	if !ok || !bytes.Contains(data, []byte("drugox:")) {
		return data, true, nil
	}
	fail := func(line int, format string, args ...any) ([]byte, bool, error) {
		return nil, false, fmt.Errorf("%s:%d: %s", name, line, fmt.Sprintf(format, args...))
	}
	var b bytes.Buffer
	lines := strings.SplitAfter(string(data), "\n")
	var stack []block // 外层的块在前
	removed := false  // 去掉过内容，最后要合并多余的空行
	for i, line := range lines {
		d, ok, err := parseDirective(line, prefix)
		if err != nil {
			return fail(i+1, "%v", err)
		}
		var top *block
		if len(stack) > 0 {
			top = &stack[len(stack)-1]
		}
		if ok {
			removed = true
			switch d.kind {
			case "file":
				if i != 0 {
					return fail(i+1, "drugox:file must be the first line")
				}
				if !on.eval(d.expr) {
					return nil, false, nil
				}
			case "if":
				stack = append(stack, block{})
				top = &stack[len(stack)-1]
				fallthrough
			case "elif":
				if top == nil {
					return fail(i+1, "drugox:elif without drugox:if")
				}
				top.active = !top.taken && on.eval(d.expr)
				top.taken = top.taken || top.active
				srcActive := !top.srcTaken && sourceFeatures.eval(d.expr)
				top.srcTaken = top.srcTaken || srcActive
				top.commented = !srcActive
			case "else":
				if top == nil {
					return fail(i+1, "drugox:else without drugox:if")
				}
				top.active, top.taken = !top.taken, true
				top.commented, top.srcTaken = top.srcTaken, true
			case "end":
				if top == nil {
					return fail(i+1, "drugox:end without drugox:if")
				}
				stack = stack[:len(stack)-1]
			}
			continue
		}
		active, commented := true, false
		for _, bl := range stack {
			active = active && bl.active
			commented = commented || bl.commented
		}
		if commented {
			uncommented, ok := uncomment(line, prefix)
			if !ok {
				return fail(i+1, "a branch that is off in the source must be commented out with %s", prefix)
			}
			line = uncommented
		}
		if active {
			b.WriteString(line)
		} else {
			removed = true
		}
	}
	if len(stack) > 0 {
		return fail(len(lines), "drugox:if without drugox:end")
	}
	if !removed {
		return data, true, nil
	}
	return squeezeBlankLines(b.Bytes()), true, nil
}

// block 是处理到的一个 drugox:if 块。
type block struct {
	active    bool // 当前这段要留下
	taken     bool // 这个块里已经选中了一段
	commented bool // 当前这段在源码里是注释掉的
	srcTaken  bool // 这个块里源码已经打开了一段
}

// uncomment 去掉 line 开头（缩进之后）的注释符号 prefix 和紧跟的一个空格；空行原样返回。
// 不以 prefix 开头时返回 false。
func uncomment(line, prefix string) (string, bool) {
	body := strings.TrimLeft(line, " \t")
	if strings.TrimSpace(body) == "" {
		return line, true
	}
	indent := line[:len(line)-len(body)]
	rest, ok := strings.CutPrefix(body, prefix)
	if !ok {
		return "", false
	}
	return indent + strings.TrimPrefix(rest, " "), true
}

// squeezeBlankLines 把连续的空行合并成一行，去掉开头的空行：去掉标记和没选中的段后留下的。
func squeezeBlankLines(data []byte) []byte {
	var b bytes.Buffer
	blank := true // 开头的空行也去掉
	for _, line := range strings.SplitAfter(string(data), "\n") {
		isBlank := strings.TrimSpace(line) == ""
		if isBlank && (blank || line == "") {
			continue
		}
		blank = isBlank
		b.WriteString(line)
	}
	return b.Bytes()
}
