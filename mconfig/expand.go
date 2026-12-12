package mconfig

import (
	"fmt"
	"slices"
	"strings"
)

// Expand 展开 s 里的环境变量引用，lookup 用来查变量的值。
//
// 只认两种写法：${NAME} 和 ${NAME:-默认值}，$$ 表示字面量 $，其他 $ 原样保留。
// ${NAME:-默认值} 在变量没设置或值为空时使用默认值；默认值按字面使用，不能包含 }。
// 替换进来的值不会再次展开。
//
// 引用了没设置、又没写默认值的变量时，返回包装了 ErrMissingEnv 的错误，
// 错误里列出所有缺失的变量名。
func Expand(s string, lookup func(string) (string, bool)) (string, error) {
	e := expander{lookup: lookup}
	out := e.expand(s)
	if err := e.err(); err != nil {
		return "", err
	}
	return out, nil
}

// expander 展开字符串并记录缺失的变量名。
type expander struct {
	lookup  func(string) (string, bool)
	missing []string
}

// err 返回缺失变量的汇总错误，没有缺失时返回 nil。
func (e *expander) err() error {
	if len(e.missing) == 0 {
		return nil
	}
	names := slices.Clone(e.missing)
	slices.Sort(names)
	names = slices.Compact(names)
	return fmt.Errorf("%w: %s", ErrMissingEnv, strings.Join(names, ", "))
}

// value 递归展开 v 里的所有字符串（包括 map 和切片里的），就地修改并返回。
func (e *expander) value(v any) any {
	switch v := v.(type) {
	case string:
		return e.expand(v)
	case map[string]any:
		for k, x := range v {
			v[k] = e.value(x)
		}
	case []any:
		for i, x := range v {
			v[i] = e.value(x)
		}
	case []string:
		for i, x := range v {
			v[i] = e.expand(x)
		}
	}
	return v
}

// expand 展开单个字符串。
func (e *expander) expand(s string) string {
	if !strings.Contains(s, "$") {
		return s
	}
	var b strings.Builder
	for {
		i := strings.IndexByte(s, '$')
		if i < 0 {
			b.WriteString(s)
			return b.String()
		}
		b.WriteString(s[:i])
		s = s[i:]

		if strings.HasPrefix(s, "$$") {
			b.WriteByte('$')
			s = s[2:]
			continue
		}
		name, def, hasDef, n := parseRef(s)
		if n == 0 {
			// 不是合法引用，$ 原样保留
			b.WriteByte('$')
			s = s[1:]
			continue
		}
		s = s[n:]

		value, found := e.lookup(name)
		switch {
		case hasDef && value == "":
			b.WriteString(def)
		case found:
			b.WriteString(value)
		default:
			e.missing = append(e.missing, name)
		}
	}
}

// parseRef 解析 s 开头的 ${NAME} 或 ${NAME:-默认值}，n 是引用占用的字节数，不是合法引用时 n 为 0。
func parseRef(s string) (name, def string, hasDef bool, n int) {
	end := strings.IndexByte(s, '}')
	if !strings.HasPrefix(s, "${") || end < 0 {
		return "", "", false, 0
	}
	name, def, hasDef = strings.Cut(s[2:end], ":-")
	if !isValidName(name) {
		return "", "", false, 0
	}
	return name, def, hasDef, end + 1
}

// isValidName 判断 s 是否是合法的变量名：字母或下划线开头，后面是字母、数字、下划线。
func isValidName(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '_', 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z':
		case '0' <= c && c <= '9' && i > 0:
		default:
			return false
		}
	}
	return true
}
