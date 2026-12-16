package cli

import (
	"context"
	"errors"
	"go/token"
	"regexp"
	"slices"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
)

// 名字的格式。
var (
	// projectNameRe 是项目名：用作应用名、可执行文件名、Docker 镜像名（要求小写）和库名。
	projectNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	// moduleNameRe 是模块名：也是 Go 包名、目录名，小写字母开头，单词之间用一个下划线分隔。
	moduleNameRe = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)
	// modulePathElemRe 是 module 路径的一段：字母、数字和 - . _ ~，不以 . 开头或结尾。
	modulePathElemRe = regexp.MustCompile(`^[A-Za-z0-9_~-]([A-Za-z0-9._~-]*[A-Za-z0-9_~-])?$`)
)

// checkProjectName 检查项目名，见 projectNameRe。
func checkProjectName(ctx context.Context, name string) error {
	if !projectNameRe.MatchString(name) {
		return errors.New(mlang.T(ctx, `invalid project name "{{.Name}}": use lowercase letters, digits, '-' and '_'; set it with --name`,
			map[string]any{"Name": name}))
	}
	return nil
}

// checkModulePath 检查 module 路径：用 / 分隔，每段见 modulePathElemRe。
func checkModulePath(ctx context.Context, p string) error {
	for elem := range strings.SplitSeq(p, "/") {
		if !modulePathElemRe.MatchString(elem) {
			return errors.New(mlang.T(ctx, `invalid module path "{{.Path}}"; set it with --mod-path, like example.com/myapp`,
				map[string]any{"Path": p}))
		}
	}
	return nil
}

// reservedNames 是不能用作模块名的名字：app 的核心配置段（模块名也是它的配置段名），
// 以及应用自带的命令（模块的命令名就是模块名）。
var reservedNames = []string{
	"app", "http", "log", "lang", "tenant", "database", "redis", "cache", "queue",
	"serve", "config", "module", "route", "job", "migrate", "version", "help", "completion",
}

// maxModuleName 是模块名的最大长度，和 app、迁移文件名里模块名的限制一致。
const maxModuleName = 64

// checkModuleName 检查模块名（--plural 也用它检查），见 moduleNameRe；模块名是包名，不能是 Go 关键字，
// 也不能和 app 的核心配置段、自带命令重名（见 reservedNames）。
func checkModuleName(ctx context.Context, name string) error {
	if !moduleNameRe.MatchString(name) || len(name) > maxModuleName {
		return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": use lowercase letters, digits and single underscores, starting with a letter, at most 64 characters, like order_item`,
			map[string]any{"Name": name}))
	}
	if token.IsKeyword(name) {
		return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": it is a Go keyword`, map[string]any{"Name": name}))
	}
	if slices.Contains(reservedNames, name) {
		return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": it is used by the app (a core config section or a built-in command)`, map[string]any{"Name": name}))
	}
	return nil
}

// camel 把 snake_case 转成 Go 的导出名：order_item → OrderItem。
func camel(s string) string {
	var b strings.Builder
	for word := range strings.SplitSeq(s, "_") {
		if word != "" {
			b.WriteString(strings.ToUpper(word[:1]) + word[1:])
		}
	}
	return b.String()
}

// plural 返回 snake_case 名字的英文复数，只变最后一个词：order_item → order_items，
// category → categories，box → boxes，day → days。只处理常见规则，不规则的（person → people）用 --plural 指定。
func plural(s string) string {
	switch {
	case len(s) >= 2 && s[len(s)-1] == 'y' && isConsonant(s[len(s)-2]):
		return s[:len(s)-1] + "ies"
	case strings.HasSuffix(s, "s"), strings.HasSuffix(s, "x"), strings.HasSuffix(s, "z"),
		strings.HasSuffix(s, "ch"), strings.HasSuffix(s, "sh"):
		return s + "es"
	}
	return s + "s"
}

// isConsonant 判断 c 是否是小写辅音字母。
func isConsonant(c byte) bool {
	return 'a' <= c && c <= 'z' && !strings.ContainsRune("aeiou", rune(c))
}

// forms 是模块名的单复数，module new 把样板名的各个词形换成新名字的对应词形。
type forms struct {
	singular string // 单数，如 product、order_item：包名、目录名、命令名、缓存 key
	plural   string // 复数，如 products、order_items：表名、路由
}

// lowerCamel 返回 snake_case 名字的小驼峰形式：order_item → orderItem。
func lowerCamel(s string) string {
	c := camel(s)
	if c == "" {
		return ""
	}
	return strings.ToLower(c[:1]) + c[1:]
}

// pairs 返回 strings.NewReplacer 用的替换对，把 f 的词形换成 to 的对应词形：
// Products → OrderItems、products → order_items、Product → OrderItem、product → order_item；
// 样板名后面紧跟大写字母时是小驼峰的标识符，换成小驼峰：productRepo → orderItemRepo。
// 同一位置上先匹配的替换对优先：小驼峰排在最前面，productRepo 不能被当成 product 加 Repo；
// 复数排在单数前面，products 不能被当成 product 加 s。
func (f forms) pairs(to forms) []string {
	var p []string
	for _, w := range [][2]string{{f.plural, to.plural}, {f.singular, to.singular}} {
		for c := 'A'; c <= 'Z'; c++ {
			p = append(p, w[0]+string(c), lowerCamel(w[1])+string(c))
		}
	}
	return append(p,
		camel(f.plural), camel(to.plural),
		f.plural, to.plural,
		camel(f.singular), camel(to.singular),
		f.singular, to.singular,
	)
}
