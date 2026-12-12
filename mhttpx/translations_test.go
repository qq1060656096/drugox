package mhttpx

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTranslationsFS(t *testing.T) {
	_, err := fs.Stat(TranslationsFS(), "zh-CN.toml")
	assert.NoError(t, err, "the root directly contains <language>.toml")
}

// TestTranslationsComplete 检查 zh-CN.toml 和代码一致：代码里每条 mlang.T 原文都有非空翻译，
// 翻译文件里每条消息要么是代码里的原文，要么是 HTTP 状态文本。
func TestTranslationsComplete(t *testing.T) {
	b, err := fs.ReadFile(TranslationsFS(), "zh-CN.toml")
	require.NoError(t, err)
	var messages map[string]map[string]string
	require.NoError(t, toml.Unmarshal(b, &messages))

	texts := sourceTexts(t)
	require.NotEmpty(t, texts)
	for text := range texts {
		assert.NotEmpty(t, messages[text]["other"], "missing translation: %q", text)
	}

	statusTexts := make(map[string]bool)
	for code := 100; code < 600; code++ {
		if s := http.StatusText(code); s != "" {
			statusTexts[s] = true
		}
	}
	for id := range messages {
		assert.True(t, texts[id] || statusTexts[id], "not used in the code: %q", id)
	}
	for _, s := range []string{"Bad Request", "Unauthorized", "Forbidden", "Not Found", "Conflict",
		"Unprocessable Entity", "Internal Server Error", "Service Unavailable"} {
		assert.NotEmpty(t, messages[s]["other"], "missing status title translation: %q", s)
	}
}

// sourceTexts 扫描本包非测试代码，返回所有 mlang.T 调用的原文（字符串字面量）。
func sourceTexts(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	texts := make(map[string]bool)
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		require.NoError(t, err)
		ast.Inspect(f, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok || len(call.Args) < 2 {
				return true
			}
			sel, ok := call.Fun.(*ast.SelectorExpr)
			if !ok || sel.Sel.Name != "T" {
				return true
			}
			if pkg, ok := sel.X.(*ast.Ident); !ok || pkg.Name != "mlang" {
				return true
			}
			if lit, ok := call.Args[1].(*ast.BasicLit); ok && lit.Kind == token.STRING {
				text, err := strconv.Unquote(lit.Value)
				require.NoError(t, err)
				texts[text] = true
			}
			return true
		})
	}
	return texts
}
