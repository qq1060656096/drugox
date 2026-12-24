package cli

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGoEditorImports 检查导入加在同一种的后面，没有同一种的时另起一组；已经有的不再加。
func TestGoEditorImports(t *testing.T) {
	const mqueue, service = drugoxPath + "/mqueue", "myapp/internal/module/book/service"
	tests := []struct{ name, src, want string }{
		{"no imports", "package a\n", "package a\n\nimport (\n\t\"errors\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n"},
		{"single import", "package a\n\nimport \"fmt\"\n\nvar _ = fmt.Sprint\n",
			"package a\n\nimport \"fmt\"\n\nimport (\n\t\"errors\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n\nvar _ = fmt.Sprint\n"},
		{"same kinds", "package a\n\nimport (\n\t\"fmt\" // 格式化\n\n\t\"" + drugoxPath + "/app\"\n\n\t\"myapp/internal/infra/idb\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"fmt\" // 格式化\n\n\t\"" + drugoxPath + "/app\"\n\t\"" + mqueue + "\"\n\n\t\"myapp/internal/infra/idb\"\n\t\"" + service + "\"\n)\n"},
		{"only third party", "package a\n\nimport (\n\t// 路由\n\t\"example.com/chi\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\n\t// 路由\n\t\"example.com/chi\"\n\n\t\"" + mqueue + "\"\n\n\t\"" + service + "\"\n)\n"},
		{"already there", "package a\n\nimport (\n\t\"errors\"\n\t\"" + mqueue + "\"\n\t\"" + service + "\"\n)\n",
			"package a\n\nimport (\n\t\"errors\"\n\t\"" + mqueue + "\"\n\t\"" + service + "\"\n)\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := parseGoFile("a.go", []byte(tt.src))
			require.NoError(t, err)
			e := newGoEditor(f)
			e.paths = []string{service, mqueue, "errors"}
			out, err := e.result("myapp")
			require.NoError(t, err)
			assert.Equal(t, tt.want, string(out))
		})
	}
}

// TestGoEditorKeepsText 检查原来没有 gofmt 过的文件不重新格式化，CRLF 换行的文件加完还是 CRLF。
func TestGoEditorKeepsText(t *testing.T) {
	from, err := parseGoFile("from.go", []byte("package a\n\nimport \"errors\"\n\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n"))
	require.NoError(t, err)
	add := func(src string) string {
		f, err := parseGoFile("a.go", []byte(src))
		require.NoError(t, err)
		e := newGoEditor(f)
		e.addDecls(from, []string{"ErrX"}, nil)
		out, err := e.result("myapp")
		require.NoError(t, err)
		return string(out)
	}
	const messy = "package a\n\nimport (\n\t\"errors\"\n)\n\nvar  a   = errors.New( \"a\" )\n"
	assert.Equal(t, messy+"\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n", add(messy))

	const clean = "package a\n\nimport (\n\t\"errors\"\n)\n\nvar a = errors.New(\"a\")\n"
	want := clean + "\n// ErrX 是错误。\nvar ErrX = errors.New(\"x\")\n"
	assert.Equal(t, strings.ReplaceAll(want, "\n", "\r\n"), add(strings.ReplaceAll(clean, "\n", "\r\n")))
}
