package templates

import (
	"io/fs"
	"path"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// entryFile 是 entry 包里允许的文件名：doc.go，以及每种调用方一个文件（http.go、cmd.go、consumer.go），
// 模块里有几个资源时前面加资源名（如 order_item_http.go），测试是同名的 _test.go。
var entryFile = regexp.MustCompile(`^(doc|([a-z][a-z0-9_]*_)?(http|cmd|consumer))(_test)?\.go$`)

// TestModuleEntryLayout 检查样板和示例的每个模块的 entry 包用同样的文件组织：包文档只写在 doc.go，
// 每种调用方一个文件，见仓库 AGENTS.md 的“项目骨架和示例”。
func TestModuleEntryLayout(t *testing.T) {
	project := Project()
	modules, err := fs.ReadDir(project, "internal/module")
	require.NoError(t, err)
	require.NotEmpty(t, modules)
	for _, m := range modules {
		if !m.IsDir() {
			continue
		}
		t.Run(m.Name(), func(t *testing.T) {
			dir := path.Join("internal/module", m.Name(), "entry")
			files, err := fs.ReadDir(project, dir)
			require.NoError(t, err, "every module has an entry package")
			names := make([]string, 0, len(files))
			for _, f := range files {
				names = append(names, f.Name())
			}
			assert.Contains(t, names, "doc.go", "the package doc of entry is in doc.go")
			for _, name := range names {
				assert.Regexp(t, entryFile, name, "entry has one file per kind of caller: http.go, cmd.go, consumer.go")
				if !strings.HasSuffix(name, ".go") {
					continue
				}
				b, err := fs.ReadFile(project, path.Join(dir, name))
				require.NoError(t, err)
				hasDoc := strings.Contains(string(b), "// Package entry ")
				assert.Equal(t, name == "doc.go", hasDoc, "%s: the package doc is in doc.go and only there", name)
			}
		})
	}
}
