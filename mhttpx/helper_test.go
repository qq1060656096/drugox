package mhttpx

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mvalid"
)

// zhContext 返回带 Translator 的 ctx：默认语言 zh-CN，加载了 TranslationsFS 和 mvalid 的翻译。
func zhContext(t *testing.T) context.Context {
	t.Helper()
	tr, err := mlang.New(mlang.Config{DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(TranslationsFS()))
	require.NoError(t, tr.Load(mvalid.TranslationsFS()))
	return mlang.WithTranslator(t.Context(), tr)
}

// decodeProblem 检查响应的 Content-Type 是 application/problem+json，并把响应体解码成 Problem。
func decodeProblem(t *testing.T, rec *httptest.ResponseRecorder) Problem {
	t.Helper()
	assert.Equal(t, "application/problem+json", rec.Header().Get("Content-Type"))
	var p Problem
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &p))
	return p
}

// ctxHandler 和 mlog 包的 handler 一样，把 ctx 里通过 mlog.WithAttrs 保存的字段加到日志上。
type ctxHandler struct {
	slog.Handler
}

// Handle 加上 ctx 里的字段后交给内部 handler。
func (h ctxHandler) Handle(ctx context.Context, r slog.Record) error {
	r.AddAttrs(mlog.AttrsFromContext(ctx)...)
	return h.Handler.Handle(ctx, r)
}

// newLogger 返回把 Debug 及以上级别的 JSON 日志写到 buf 的 logger，会带上 ctx 里的字段。
func newLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(ctxHandler{slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})})
}

// captureDefaultLog 把 slog 默认 logger 换成写到缓冲区的 newLogger，测试结束时恢复。
func captureDefaultLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(newLogger(&buf))
	t.Cleanup(func() { slog.SetDefault(old) })
	return &buf
}

// logRecords 把 buf 里的 JSON 日志逐行解码。
func logRecords(t *testing.T, buf *bytes.Buffer) []map[string]any {
	t.Helper()
	var records []map[string]any
	for line := range bytes.Lines(buf.Bytes()) {
		var m map[string]any
		require.NoError(t, json.Unmarshal(line, &m))
		records = append(records, m)
	}
	return records
}
