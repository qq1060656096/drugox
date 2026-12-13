//go:build ragmodel

package main

import (
	"os"
	"testing"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/query"
	"github.com/stretchr/testify/require"
)

// TestLocalModel 用事先准备好的本地模型跑原文、引用、同来源更新和空库场景，不自动拉取模型。
func TestLocalModel(t *testing.T) {
	endpoint := os.Getenv("DRUGOX_TEST_OLLAMA_URL")
	if endpoint == "" {
		t.Skip("DRUGOX_TEST_OLLAMA_URL is not set")
	}
	f := newFixture(t, endpoint)
	const q = "部署手册中服务的默认监听端口是多少？"
	var out query.Answer
	f.post(t, "ask", q, &out)
	require.False(t, out.Grounded)
	for _, port := range []string{"19081", "29082"} {
		require.NoError(t, f.importText(t, "# 部署手册\n\n服务的默认监听端口是 "+port+"。"))
		f.post(t, "ask", q, &out)
		require.True(t, out.Grounded)
		require.Contains(t, out.Answer, port)
		require.Len(t, out.Citations, 1)
		require.Equal(t, "deploy", out.Citations[0].Source)
		require.Contains(t, out.Citations[0].Text, port)
	}
	f.post(t, "ask", "月球背面的岩石成分是什么？", &out)
	t.Logf("unrelated question: grounded=%t citations=%d", out.Grounded, len(out.Citations))
}
