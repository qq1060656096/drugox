package entry

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/query"
)

// TestImportCommand 校验必填参数、文件打开和实际传给导入器的来源键与内容。
func TestImportCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "guide.md")
	require.NoError(t, os.WriteFile(path, []byte("test document"), 0600))
	calls := 0
	cmd := Command(func() ImportFunc {
		return func(_ context.Context, source, ext string, r io.Reader) (int, error) {
			calls++
			require.Equal(t, "guide", source)
			require.Equal(t, ".md", ext)
			b, err := io.ReadAll(r)
			require.NoError(t, err)
			require.Equal(t, "test document", string(b))
			return 1, nil
		}
	})
	var out bytes.Buffer
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"import", path})
	require.Error(t, cmd.ExecuteContext(t.Context()))
	require.Zero(t, calls)
	out.Reset()
	cmd.SetArgs([]string{"import", "--source", "guide", path})
	require.NoError(t, cmd.ExecuteContext(t.Context()))
	require.JSONEq(t, `{"chunks":1}`, out.String())
	require.Equal(t, 1, calls)
}

// TestBadQueries 确保路径不能通过 HTTP 提交，空白问题不访问模型。
func TestBadQueries(t *testing.T) {
	svc, err := query.New(nil, nil, nil, "bge:1024", 4, .55)
	require.NoError(t, err)
	r := chi.NewRouter()
	Routes(r, svc)
	for _, route := range []string{"search", "ask"} {
		for _, tc := range []struct {
			body string
			code int
		}{{`{"file":"guide.md"}`, 400}, {`{"question":" "}`, 422}} {
			req := httptest.NewRequest("POST", "/rag/"+route, strings.NewReader(tc.body))
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, req)
			require.Equal(t, tc.code, rec.Code)
		}
	}
}
