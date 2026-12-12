package service

import (
	"go/parser"
	"go/token"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNoTransportImports 检查本包不直接引用 HTTP、命令行、消息队列这些调用方式的包：
// service 给所有入口共用，调用方式相关的代码写在 entry 包里，发送消息写在 data 包里。
func TestNoTransportImports(t *testing.T) {
	forbidden := []string{
		"net/http",
		"github.com/go-chi/chi/v5",
		"github.com/qq1060656096/drugox/mhttpx",
		"github.com/spf13/cobra",
		"github.com/qq1060656096/drugox/mqueue",
	}
	files, err := filepath.Glob("*.go")
	require.NoError(t, err)
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, parser.ImportsOnly)
		require.NoError(t, err)
		for _, imp := range f.Imports {
			path, err := strconv.Unquote(imp.Path.Value)
			require.NoError(t, err)
			assert.NotContains(t, forbidden, path, "%s imports %s; put transport code in the entry package", name, path)
		}
	}
}
