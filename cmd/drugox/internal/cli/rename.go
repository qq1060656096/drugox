package cli

import (
	"context"
	"errors"
	"go/token"
	"path"
	"regexp"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/profiles"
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

// checkModuleName 检查模块名（--plural 也用它检查），见 moduleNameRe；模块名是包名，不能是 Go 关键字。
func checkModuleName(ctx context.Context, name string) error {
	if !moduleNameRe.MatchString(name) {
		return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": use lowercase letters, digits and single underscores, starting with a letter, like order_item`,
			map[string]any{"Name": name}))
	}
	if token.IsKeyword(name) {
		return errors.New(mlang.T(ctx, `invalid name "{{.Name}}": it is a Go keyword`, map[string]any{"Name": name}))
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
	singular string // 单数，如 article、order_item：包名、目录名、缓存 key、路由
	plural   string // 复数，如 articles、order_items：表名、路由
}

// pairs 返回 strings.NewReplacer 用的替换对，把 f 的词形换成 to 的对应词形：
// Articles → OrderItems、articles → order_items、Article → OrderItem、article → order_item。
// 复数排在单数前面：同一位置上先匹配的替换对优先，articles 不能被当成 article 加 s。
func (f forms) pairs(to forms) []string {
	return []string{
		camel(f.plural), camel(to.plural),
		f.plural, to.plural,
		camel(f.singular), camel(to.singular),
		f.singular, to.singular,
	}
}

// projectPairs 返回 profile 文件里约定的三处替换：导入前缀 github.com/qq1060656096/drugox/profiles/<profile>
// 换成 modulePath，占位词 drugox-<profile> 换成项目名 name，drugox_<profile> 换成 name 里的连字符换成下划线。
func projectPairs(p profiles.Profile, modulePath, name string) []string {
	return []string{
		p.ImportPath(), modulePath,
		"drugox-" + p.Name, name,
		"drugox_" + p.Name, strings.ReplaceAll(name, "-", "_"),
	}
}

// appName 从 module 路径推出项目名：最后一段转小写，字母、数字、- 和 _ 以外的字符换成 -。
// module new 用它替换样板里的占位词（如集成测试的库名前缀）。
func appName(modulePath string) string {
	return strings.Map(func(r rune) rune {
		if 'a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '_' {
			return r
		}
		return '-'
	}, strings.ToLower(path.Base(modulePath)))
}
