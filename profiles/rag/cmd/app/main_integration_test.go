//go:build integration

package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/query"
	"github.com/stretchr/testify/require"
)

// TestKnowledge 走真实 CLI、路由、迁移和 pgvector；仅模型替换为可计数的本地服务。
func TestKnowledge(t *testing.T) {
	var chats atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/embed":
			var in struct{ Input []string }
			if json.NewDecoder(r.Body).Decode(&in) != nil {
				http.Error(w, "bad input", 400)
				return
			}
			vs := make([][]float32, len(in.Input))
			for i, s := range in.Input {
				if strings.Contains(s, "broken") {
					http.Error(w, "offline", 503)
					return
				}
				v := make([]float32, biz.Dimensions)
				if strings.Contains(s, "birds") {
					v[1] = 1
				} else {
					v[0] = 1
				}
				vs[i] = v
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": vs})
		case "/api/chat":
			chats.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{"done": true, "message": map[string]string{"content": `{"grounded":true,"answer":"19081","references":[1]}`}})
		default:
			http.NotFound(w, r)
		}
	}))
	defer model.Close()
	f := newFixture(t, model.URL)
	const doc = "# 部署\n\n默认端口 19081。"
	require.NoError(t, f.importText(t, doc))
	require.NoError(t, f.importText(t, doc))
	var search struct{ Hits []biz.Hit }
	f.post(t, "search", "默认端口？", &search)
	require.Len(t, search.Hits, 1)
	require.Equal(t, "部署", search.Hits[0].Title)
	require.Equal(t, int32(0), chats.Load())
	var out query.Answer
	f.post(t, "ask", "默认端口？", &out)
	require.True(t, out.Grounded)
	require.Equal(t, "19081", out.Answer)
	require.Len(t, out.Citations, 1)
	require.Equal(t, "deploy", out.Citations[0].Source)
	require.Equal(t, 1, out.Citations[0].Paragraph)
	require.Contains(t, out.Citations[0].Text, "19081")
	f.post(t, "ask", "birds", &out)
	require.False(t, out.Grounded)
	require.Empty(t, out.Citations)
	require.Equal(t, "未找到依据", out.Answer)
	require.Equal(t, int32(1), chats.Load())
	require.NoError(t, f.importText(t, strings.ReplaceAll(doc, "19081", "29082")))
	require.Error(t, f.importText(t, "broken"))
	f.post(t, "search", "默认端口？", &search)
	require.Len(t, search.Hits, 1)
	require.Contains(t, search.Hits[0].Text, "29082")
	require.NotContains(t, search.Hits[0].Text, "19081")
}
