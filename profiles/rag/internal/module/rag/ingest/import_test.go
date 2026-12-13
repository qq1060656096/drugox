package ingest

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/qq1060656096/drugox/profiles/rag/internal/module/rag/biz"
	"github.com/stretchr/testify/require"
)

type embedFunc func(context.Context, []string) ([][]float32, error)

func (f embedFunc) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return f(ctx, texts)
}

type recordingStore struct {
	biz.Store
	chunks []biz.Embedded
	calls  int
}

func (s *recordingStore) Replace(_ context.Context, _, _ string, chunks []biz.Embedded) error {
	s.calls++
	s.chunks = chunks
	return nil
}

// TestImport 验证中文标题、段内偏移及片段与向量的对应关系。
func TestImport(t *testing.T) {
	store := new(recordingStore)
	model := embedFunc(func(_ context.Context, texts []string) ([][]float32, error) {
		require.Len(t, texts, 3)
		require.Equal(t, "标题\n续", texts[1])
		vs := make([][]float32, len(texts))
		for i := range vs {
			vs[i] = make([]float32, biz.Dimensions)
			vs[i][i] = 1
		}
		return vs, nil
	})
	doc := "\xef\xbb\xbf# 标题\r\n\r\n" + strings.Repeat("中", chunkRunes) + "续\r\n\r\n末段"
	n, err := Import(t.Context(), store, model, "bge:1024", "manual", ".MD", strings.NewReader(doc))
	require.NoError(t, err)
	require.Equal(t, 3, n)
	require.Equal(t, 1, store.calls)
	c := store.chunks[1]
	require.Equal(t, biz.Chunk{Source: "manual", Title: "标题", Paragraph: 1, Offset: chunkRunes, Text: "续"}, c.Chunk)
	require.Equal(t, float32(1), c.Vector[1])
	require.Equal(t, 2, store.chunks[2].Paragraph)
}

// TestImportRejectsInput 拒绝无法安全切分或超过限制的文档。
func TestImportRejectsInput(t *testing.T) {
	for _, tc := range []struct{ name, source, ext, doc string }{
		{"missing source", "  ", ".md", "ok"},
		{"bad extension", "id", ".bin", "ok"},
		{"empty", "id", ".txt", " \n"},
		{"heading only", "id", ".md", "# Title"},
		{"invalid utf8", "id", ".txt", "\xff"},
		{"over limit", "id", ".txt", strings.Repeat("a", maxBytes+1)},
		{"too many chunks", "id", ".txt", strings.Repeat("a\n\n", maxChunks+1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Import(t.Context(), nil, nil, "s", tc.source, tc.ext, strings.NewReader(tc.doc))
			require.Error(t, err)
		})
	}
}

// TestFailedBatchNeverReplaces 验证后续批次失败和取消不会覆盖旧文档。
func TestFailedBatchNeverReplaces(t *testing.T) {
	failure := errors.New("model unavailable")
	calls := 0
	store := new(recordingStore)
	model := embedFunc(func(_ context.Context, ss []string) ([][]float32, error) {
		calls++
		if calls == 2 {
			return nil, failure
		}
		vv := make([][]float32, len(ss))
		for i := range vv {
			vv[i] = make([]float32, biz.Dimensions)
			vv[i][0] = 1
		}
		return vv, nil
	})
	_, err := Import(t.Context(), store, model, "s", "manual", ".txt", strings.NewReader(strings.Repeat("line\n\n", batchSize+1)))
	require.ErrorIs(t, err, failure)
	require.Zero(t, store.calls)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = Import(ctx, store, model, "s", "manual", ".txt", strings.NewReader("abc"))
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, 2, calls)
	require.Zero(t, store.calls)
}
