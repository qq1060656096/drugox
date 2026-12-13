package ollama

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestModelProtocols 对照本地 HTTP 服务验证请求与结构化响应。
func TestModelProtocols(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "POST", r.Method)
		var in map[string]any
		if !assert.NoError(t, json.NewDecoder(r.Body).Decode(&in)) {
			return
		}
		switch r.URL.Path {
		case "/api/embed":
			assert.Equal(t, "emb", in["model"])
			assert.Equal(t, false, in["truncate"])
			assert.Equal(t, []any{"alpha", "beta"}, in["input"])
			v := make([]float32, biz.Dimensions)
			v[0] = 1
			w2 := make([]float32, biz.Dimensions)
			w2[1] = 1
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": [][]float32{v, w2}})
		case "/api/chat":
			assert.Equal(t, "chat", in["model"])
			assert.Equal(t, false, in["stream"])
			assert.Contains(t, in["format"], "properties")
			messages := in["messages"].([]any)
			assert.Contains(t, messages[1].(map[string]any)["content"], "source passage")
			_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]string{"content": `{"grounded":true,"answer":"42","references":[1]}`}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	c, err := New(srv.URL, "emb", "chat", time.Second)
	require.NoError(t, err)
	v, err := c.Embed(t.Context(), []string{"alpha", "beta"})
	require.NoError(t, err)
	require.Equal(t, float32(1), v[1][1])
	d, err := c.Generate(t.Context(), "what?", []biz.Hit{{Chunk: biz.Chunk{Text: "source passage"}}})
	require.NoError(t, err)
	require.Equal(t, biz.Draft{Grounded: true, Answer: "42", References: []int{1}}, d)
}

// TestModelFailures 检查模型响应缺失、服务错误与响应大小限制。
func TestModelFailures(t *testing.T) {
	for _, tc := range []struct {
		name, path, body string
		code             int
	}{
		{"missing model", "embed", "private provider diagnostic", 404},
		{"count mismatch", "embed", `{"embeddings":[]}`, 200},
		{"dimension mismatch", "embed", `{"embeddings":[[1]]}`, 200},
		{"malformed json", "embed", "{", 200},
		{"incomplete answer", "chat", `{"done":false}`, 200},
		{"missing answer fields", "chat", `{"done":true,"message":{"content":"{}"}}`, 200},
		{"response limit", "chat", strings.Repeat("a", (2<<20)+1), 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.code); _, _ = w.Write([]byte(tc.body)) }))
			defer srv.Close()
			c, err := New(srv.URL, "a", "b", time.Second)
			require.NoError(t, err)
			if tc.path == "embed" {
				_, err = c.Embed(t.Context(), []string{"private input"})
			} else {
				_, err = c.Generate(t.Context(), "private input", nil)
			}
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private")
		})
	}
}

// TestCancellation 验证模型请求响应调用方取消。
func TestCancellation(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("{")) }))
	defer srv.Close()
	c, err := New(srv.URL, "a", "b", time.Minute)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = c.Embed(ctx, []string{"x"})
	require.ErrorIs(t, err, context.Canceled)
}
