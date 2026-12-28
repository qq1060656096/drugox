// Package docs 放跨包的文档；本包只有测试，检查仓库里所有 Markdown 文档的链接和中英文版本。
package docs

import (
	"bufio"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// repoRoot 是仓库根目录，相对本包目录。
const repoRoot = ".."

// doc 是一份解析过的 Markdown 文档。
type doc struct {
	name     string   // 相对仓库根目录，/ 分隔
	lines    []string // 每一行，不含换行
	headings []heading
	links    []link
}

// heading 是代码块外的一个标题。
type heading struct {
	level int
	text  string
}

// link 是代码块和行内代码外的一个链接。
type link struct {
	line   int // 从 1 开始
	target string
}

var (
	// headingRe 匹配 ATX 标题：# 到 ######，后面有空格。
	headingRe = regexp.MustCompile(`^(#{1,6})\s+(.*?)\s*#*\s*$`)
	// linkRe 匹配行内链接和图片的目标，忽略可选的标题。
	linkRe = regexp.MustCompile(`\]\(([^()\s]+)(?:\s+"[^"]*")?\)`)
	// codeSpanRe 匹配行内代码，找链接前先去掉。
	codeSpanRe = regexp.MustCompile("`+[^`]*`+")
	// htmlAnchorRe 匹配 <a id="..."> 或 <a name="...">。
	htmlAnchorRe = regexp.MustCompile(`<a\s+(?:id|name)="([^"]+)"`)
	// schemeRe 匹配外部链接的协议，如 https:、mailto:。
	schemeRe = regexp.MustCompile(`^[a-zA-Z][a-zA-Z0-9+.-]*:`)
)

// loadDocs 读出仓库里所有 .md 文件，跳过以 . 开头的目录（.git、.claude、.drugox 等）和根目录下的 build：
// build 是 .gitignore 里忽略的构建产物，里面的文档不是仓库的，有坏链接也不归这里查。
func loadDocs(t *testing.T) map[string]*doc {
	t.Helper()
	docs := map[string]*doc{}
	err := filepath.WalkDir(repoRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != repoRoot && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			if p == filepath.Join(repoRoot, "build") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".md") {
			return nil
		}
		rel, err := filepath.Rel(repoRoot, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		docs[filepath.ToSlash(rel)] = parse(filepath.ToSlash(rel), string(data))
		return nil
	})
	require.NoError(t, err)
	require.NotEmpty(t, docs)
	return docs
}

// parse 解析文档 name 的内容 src：代码块里的标题和链接都不算。
func parse(name, src string) *doc {
	d := &doc{name: name}
	fence := ""
	sc := bufio.NewScanner(strings.NewReader(src))
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		line := sc.Text()
		d.lines = append(d.lines, line)
		trimmed := strings.TrimLeft(line, " ")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			continue
		}
		if m := headingRe.FindStringSubmatch(line); m != nil {
			d.headings = append(d.headings, heading{level: len(m[1]), text: m[2]})
		}
		for _, m := range linkRe.FindAllStringSubmatch(codeSpanRe.ReplaceAllString(line, ""), -1) {
			d.links = append(d.links, link{line: n, target: m[1]})
		}
	}
	return d
}

// anchors 返回文档的锚点：按 GitHub 的规则从标题生成，重复的依次加 -1、-2，再加上 HTML 的 id 和 name。
func (d *doc) anchors() map[string]bool {
	seen := map[string]int{}
	out := map[string]bool{}
	for _, h := range d.headings {
		s := slug(h.text)
		if n := seen[s]; n > 0 {
			out[s+"-"+strconv.Itoa(n)] = true
		} else {
			out[s] = true
		}
		seen[s]++
	}
	for _, line := range d.lines {
		for _, m := range htmlAnchorRe.FindAllStringSubmatch(line, -1) {
			out[m[1]] = true
		}
	}
	return out
}

// mdLinkTextRe 匹配标题里的链接 [文字](目标)，生成锚点时只留文字。
var mdLinkTextRe = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// slug 按 GitHub 的规则把标题变成锚点：转小写，只留字母、数字、-、_，空格换成 -。
func slug(text string) string {
	text = mdLinkTextRe.ReplaceAllString(text, "$1")
	var b strings.Builder
	for _, r := range strings.ToLower(text) {
		switch {
		case r == ' ':
			b.WriteRune('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// resolve 返回文档 from 里链接 target 指向的文件（相对仓库根目录）和锚点；外部链接返回 ok 为 false。
func resolve(from, target string) (file, anchor string, ok bool) {
	if schemeRe.MatchString(target) {
		return "", "", false
	}
	file, anchor, _ = strings.Cut(target, "#")
	if file == "" {
		file = from
	} else {
		file = path.Join(path.Dir(from), file)
	}
	return file, anchor, true
}

// exists 报告仓库里有没有 name（文件或目录）；profile 里的文件可以是生成前的 name.tmpl。
func exists(name string) bool {
	for _, p := range []string{name, name + ".tmpl"} {
		if _, err := os.Stat(filepath.Join(repoRoot, filepath.FromSlash(p))); err == nil {
			return true
		}
	}
	return false
}

// TestLinks 检查每个相对链接指向的文件存在；指向 Markdown 文档的锚点，文档里要有这个标题。
func TestLinks(t *testing.T) {
	docs := loadDocs(t)
	for _, d := range docs {
		for _, l := range d.links {
			file, anchor, ok := resolve(d.name, l.target)
			if !ok {
				continue
			}
			if strings.HasPrefix(file, "../") {
				t.Errorf("%s:%d: link %s points outside the repository", d.name, l.line, l.target)
				continue
			}
			if !exists(file) {
				t.Errorf("%s:%d: link %s: %s does not exist", d.name, l.line, l.target, file)
				continue
			}
			if anchor == "" {
				continue
			}
			target, ok := docs[file]
			if !ok {
				continue // 锚点只检查 Markdown 文档
			}
			if a, err := url.PathUnescape(anchor); err == nil {
				anchor = a
			}
			if !target.anchors()[anchor] {
				t.Errorf("%s:%d: link %s: %s has no heading for #%s", d.name, l.line, l.target, file, anchor)
			}
		}
	}
}

// paired 报告文档 name 是否必须有中英文两个版本：根目录和 mdb 的 README，以及教程 docs/tutorial、成长示例 docs/grow
// 和 SaaS 教程 docs/saas 下的文档。其他文档只有中文版。
func paired(name string) bool {
	return name == "README.md" || name == "README.en.md" || name == "mdb/README.md" || name == "mdb/README.en.md" || strings.HasPrefix(name, "docs/tutorial/") ||
		strings.HasPrefix(name, "docs/grow/") || strings.HasPrefix(name, "docs/saas/")
}

// counterpart 返回中文版 x.md 对应的英文版 x.en.md，或者反过来，以及 name 是不是英文版。
func counterpart(name string) (other string, english bool) {
	if s, ok := strings.CutSuffix(name, ".en.md"); ok {
		return s + ".md", true
	}
	return strings.TrimSuffix(name, ".md") + ".en.md", false
}

// switchLine 返回文档标题下第一行非空行，没有标题时返回空字符串。
func switchLine(d *doc) (line string, n int) {
	title := -1
	for i, l := range d.lines {
		if title < 0 {
			if strings.HasPrefix(l, "# ") {
				title = i
			}
			continue
		}
		if strings.TrimSpace(l) != "" {
			return l, i + 1
		}
	}
	return "", 0
}

// TestTranslations 检查中英文版本：
//   - 根目录的 README、教程、成长示例和 SaaS 教程都有另一种语言的版本，标题下第一行是切换链接；
//   - 两个版本的标题层级一一对应；
//   - 英文版链接到有英文版的文档时用英文版，中文版除了切换链接都链接中文版。
func TestTranslations(t *testing.T) {
	docs := loadDocs(t)
	for name, d := range docs {
		other, english := counterpart(name)
		if paired(name) {
			od, ok := docs[other]
			if !assert.True(t, ok, "%s has no %s", name, other) {
				continue
			}
			want := "简体中文 | [English](" + path.Base(other) + ")"
			if english {
				want = "[简体中文](" + path.Base(other) + ") | English"
			}
			line, n := switchLine(d)
			assert.Equal(t, want, line, "%s:%d: the line under the title switches the language", name, n)
			if !english {
				assert.Equal(t, levels(d), levels(od), "%s and %s have different headings", name, other)
			}
		}
		_, sn := switchLine(d)
		for _, l := range d.links {
			if l.line == sn {
				continue
			}
			file, _, ok := resolve(name, l.target)
			if !ok {
				continue
			}
			if english && strings.HasSuffix(file, ".md") && !strings.HasSuffix(file, ".en.md") {
				if en, _ := counterpart(file); docs[en] != nil {
					t.Errorf("%s:%d: link %s should point to the English version %s", name, l.line, l.target, en)
				}
			}
			if !english && strings.HasSuffix(file, ".en.md") {
				t.Errorf("%s:%d: link %s points to an English version from a Chinese document", name, l.line, l.target)
			}
		}
	}
}

// levels 返回文档各个标题的层级，如 [1 2 2 3]。
func levels(d *doc) []int {
	out := make([]int, len(d.headings))
	for i, h := range d.headings {
		out[i] = h.level
	}
	return out
}
