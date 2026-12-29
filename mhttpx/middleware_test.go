package mhttpx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlog"
)

func TestRequestID(t *testing.T) {
	tests := []struct {
		name   string
		header string
		keep   bool // 是否沿用请求头里的值
	}{
		{name: "missing", header: "", keep: false},
		{name: "valid", header: "abc-123_X.y", keep: true},
		{name: "max length", header: strings.Repeat("a", 128), keep: true},
		{name: "too long", header: strings.Repeat("a", 129), keep: false},
		{name: "space", header: "abc def", keep: false},
		{name: "html", header: "<script>", keep: false},
		{name: "non ascii", header: "请求", keep: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ctx context.Context
			h := RequestID(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ctx = r.Context()
			}))
			r := httptest.NewRequest(http.MethodGet, "/", nil)
			if tt.header != "" {
				r.Header.Set("X-Request-ID", tt.header)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)

			id := rec.Header().Get("X-Request-ID")
			if tt.keep {
				assert.Equal(t, tt.header, id)
			} else {
				assert.NotEqual(t, tt.header, id)
				assert.Len(t, id, 26, "crypto/rand.Text generates 26 characters")
			}
			assert.True(t, validRequestID(id))
			require.NotNil(t, ctx)
			assert.Equal(t, id, RequestIDFromContext(ctx))
			assert.Equal(t, []slog.Attr{slog.String("request_id", id)}, mlog.AttrsFromContext(ctx))
		})
	}
}

func TestRequestIDGeneratesUnique(t *testing.T) {
	ids := make(map[string]bool)
	h := RequestID(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	for range 100 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
		ids[rec.Header().Get("X-Request-ID")] = true
	}
	assert.Len(t, ids, 100)
}

func TestRequestIDFromContextEmpty(t *testing.T) {
	assert.Empty(t, RequestIDFromContext(t.Context()))
	assert.Empty(t, RequestIDFromContext(nil)) //nolint:staticcheck // 测试 nil ctx
}

func TestAccessLog(t *testing.T) {
	tests := []struct {
		name       string
		h          http.HandlerFunc
		wantStatus float64
		wantBytes  float64
	}{
		{
			name:       "write nothing",
			h:          func(http.ResponseWriter, *http.Request) {},
			wantStatus: 200,
		},
		{
			name: "implicit 200",
			h: func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte("hello"))
				_, _ = w.Write([]byte(" world"))
			},
			wantStatus: 200,
			wantBytes:  11,
		},
		{
			name: "json",
			h: Handle(func(w http.ResponseWriter, _ *http.Request) error {
				return WriteJSON(w, http.StatusCreated, map[string]int{"id": 1})
			}),
			wantStatus: 201,
			wantBytes:  8,
		},
		{
			name: "error",
			h: Handle(func(http.ResponseWriter, *http.Request) error {
				return Forbidden("")
			}),
			wantStatus: 403,
			wantBytes:  float64(len(`{"type":"about:blank","title":"Forbidden","status":403,"instance":"/articles","request_id":"req-1"}`)),
		},
		{
			name: "status written twice",
			h: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusAccepted)
				w.WriteHeader(http.StatusInternalServerError) // 无效，net/http 只用第一次的
			},
			wantStatus: 202,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := RequestID(AccessLog(newLogger(&buf))(tt.h))
			r := httptest.NewRequest(http.MethodPost, "/articles?page=1", nil)
			r.Header.Set("X-Request-ID", "req-1")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)

			assert.Equal(t, int(tt.wantStatus), rec.Code)
			assert.Equal(t, 1, strings.Count(buf.String(), `"request_id"`), "request_id appears only once")
			records := logRecords(t, &buf)
			require.Len(t, records, 1)
			rec0 := records[0]
			assert.Equal(t, "INFO", rec0["level"])
			assert.Equal(t, "http request", rec0["msg"])
			assert.Equal(t, http.MethodPost, rec0["method"])
			assert.Equal(t, "/articles", rec0["path"])
			assert.Equal(t, tt.wantStatus, rec0["status"])
			assert.Equal(t, tt.wantBytes, rec0["bytes"])
			assert.Contains(t, rec0, "duration")
			assert.Equal(t, "req-1", rec0["request_id"])
		})
	}
}

// TestAccessLogWriteTimeout 用真实的 http.Server 验证：处理时间超过 WriteTimeout 时客户端收不到响应，访问日志标出来；
// 处理器自己改过写期限（SSE）或接管了连接（WebSocket）时不标。
func TestAccessLogWriteTimeout(t *testing.T) {
	const timeout = 100 * time.Millisecond
	slow := func(w http.ResponseWriter) {
		time.Sleep(2 * timeout)
		_, _ = w.Write([]byte("done"))
	}
	tests := []struct {
		name     string
		h        http.HandlerFunc
		wantBody string // 为空时期望请求失败
		wantWarn bool
	}{
		{name: "fast", h: func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("done")) }, wantBody: "done"},
		{name: "slow", h: func(w http.ResponseWriter, _ *http.Request) { slow(w) }, wantWarn: true},
		{
			name: "deadline cleared by the handler",
			h: func(w http.ResponseWriter, _ *http.Request) {
				assert.NoError(t, http.NewResponseController(w).SetWriteDeadline(time.Time{}))
				slow(w)
			},
			wantBody: "done",
		},
		{
			name: "hijacked",
			h: func(w http.ResponseWriter, _ *http.Request) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if assert.NoError(t, err) {
					time.Sleep(2 * timeout)
					_, _ = io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 4\r\n\r\ndone")
					_ = conn.Close()
				}
			},
			wantBody: "done",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			l := newLogger(&buf)
			done := make(chan struct{})
			h := AccessLog(l)(Recoverer(l)(tt.h)) // Recoverer 又包了一层 ResponseWriter，也要认得出
			srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				defer close(done)
				h.ServeHTTP(w, r)
			}))
			srv.Config.WriteTimeout = timeout
			srv.Start()
			defer srv.Close()

			resp, err := http.Post(srv.URL, "text/plain", nil) // POST 失败时客户端不会自动重发
			if tt.wantBody == "" {
				assert.ErrorIs(t, err, io.EOF)
			} else if assert.NoError(t, err) {
				body, err := io.ReadAll(resp.Body)
				assert.NoError(t, err)
				assert.Equal(t, tt.wantBody, string(body))
				_ = resp.Body.Close()
			}
			<-done
			records := logRecords(t, &buf)
			require.Len(t, records, 1)
			if tt.wantWarn {
				assert.Equal(t, "WARN", records[0]["level"])
				assert.Equal(t, true, records[0]["write_timeout_exceeded"])
			} else {
				assert.Equal(t, "INFO", records[0]["level"])
				assert.NotContains(t, records[0], "write_timeout_exceeded")
			}
		})
	}
}

func TestAccessLogNilLogger(t *testing.T) {
	logs := captureDefaultLog(t)
	h := AccessLog(nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	assert.Contains(t, logs.String(), `"msg":"http request"`)
}

func TestResponseWriterInterfaces(t *testing.T) {
	var buf bytes.Buffer
	h := AccessLog(newLogger(&buf))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		f, ok := w.(http.Flusher)
		require.True(t, ok, "http.Flusher must be preserved")
		f.Flush()

		rc := http.NewResponseController(w)
		assert.NoError(t, rc.Flush())
		_, _, err := rc.Hijack()
		assert.ErrorIs(t, err, http.ErrNotSupported, "ResponseRecorder does not support Hijack")
		_, _, err = w.(http.Hijacker).Hijack()
		assert.ErrorIs(t, err, http.ErrNotSupported)
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))

	assert.True(t, rec.Flushed)
	assert.Equal(t, http.StatusOK, rec.Code)
	assert.Contains(t, buf.String(), `"status":200`)
}

// http.ResponseController 设置的期限要传到原始的 ResponseWriter：SetWriteDeadline 由 responseWriter 转交，
// SetReadDeadline 没有实现，靠 Unwrap 找到。
func TestResponseWriterUnwrap(t *testing.T) {
	var buf bytes.Buffer
	srv := httptest.NewServer(AccessLog(newLogger(&buf))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, ok := w.(*responseWriter)
		assert.True(t, ok, "the handler should get the wrapped writer")
		assert.NoError(t, http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Minute)),
			"the deadline should reach the server's writer")
		assert.NoError(t, http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Minute)),
			"the deadline should reach the server's writer through Unwrap")
		w.WriteHeader(http.StatusNoContent)
	})))
	defer srv.Close()

	resp, err := http.Get(srv.URL)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
}

func TestRecoverer(t *testing.T) {
	tests := []struct {
		name       string
		h          http.HandlerFunc
		wantStatus int
		wantPanic  string
	}{
		{
			name:       "string",
			h:          func(http.ResponseWriter, *http.Request) { panic("boom") },
			wantStatus: http.StatusInternalServerError,
			wantPanic:  "boom",
		},
		{
			name:       "error",
			h:          func(http.ResponseWriter, *http.Request) { panic(errors.New("bad state")) },
			wantStatus: http.StatusInternalServerError,
			wantPanic:  "bad state",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := RequestID(Recoverer(newLogger(&buf))(tt.h))
			r := httptest.NewRequest(http.MethodGet, "/articles", nil)
			r.Header.Set("X-Request-ID", "req-1")
			rec := httptest.NewRecorder()
			require.NotPanics(t, func() { h.ServeHTTP(rec, r) })

			assert.Equal(t, tt.wantStatus, rec.Code)
			assert.Equal(t, Problem{
				Type: "about:blank", Title: "Internal Server Error", Status: http.StatusInternalServerError,
				Instance: "/articles", RequestID: "req-1",
			}, decodeProblem(t, rec))

			records := logRecords(t, &buf)
			require.Len(t, records, 1)
			assert.Equal(t, "ERROR", records[0]["level"])
			panicAttr, ok := records[0]["panic"].(map[string]any)
			require.True(t, ok, "the panic field should be an mlog.Recovered group")
			assert.Equal(t, tt.wantPanic, panicAttr["value"])
			assert.NotEmpty(t, panicAttr["type"])
			assert.Contains(t, panicAttr["stack"], "TestRecoverer")
			assert.Equal(t, "req-1", records[0]["request_id"])
		})
	}
}

// TestAbortStartedResponse 用真实的连接验证：响应写了一半才出错或 panic 时中断连接，
// 客户端读响应体时得到错误，不会把没传完的内容当成完整的。
func TestAbortStartedResponse(t *testing.T) {
	partial := func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/csv")
		_, _ = w.Write([]byte("id,title\n"))
		w.(http.Flusher).Flush()
	}
	tests := []struct {
		name    string
		h       http.HandlerFunc
		wantMsg string
	}{
		{
			name:    "error",
			h:       Handle(func(w http.ResponseWriter, _ *http.Request) error { partial(w); return errors.New("boom") }),
			wantMsg: "http request failed after the response started",
		},
		{
			name: "client error",
			h: Handle(func(w http.ResponseWriter, _ *http.Request) error {
				partial(w)
				return NotFound("Article not found")
			}),
			wantMsg: "http request failed after the response started",
		},
		{
			name:    "panic",
			h:       func(w http.ResponseWriter, _ *http.Request) { partial(w); panic("boom") },
			wantMsg: "http handler panic",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			l := newLogger(&buf)
			srv := httptest.NewServer(AccessLog(l)(Recoverer(l)(ErrorLog(l)(tt.h))))
			resp, err := http.Get(srv.URL + "/export")
			require.NoError(t, err)
			body, err := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			srv.Close() // 等请求处理完，日志才写完

			assert.ErrorIs(t, err, io.ErrUnexpectedEOF)
			assert.Equal(t, "id,title\n", string(body), "nothing should be appended")
			records := logRecords(t, &buf)
			require.Len(t, records, 2)
			assert.Equal(t, "ERROR", records[0]["level"])
			assert.Equal(t, tt.wantMsg, records[0]["msg"])
			assert.Equal(t, "/export", records[0]["path"])
			assert.Equal(t, "http request", records[1]["msg"])
			assert.Equal(t, float64(http.StatusOK), records[1]["status"])
			assert.Equal(t, true, records[1]["aborted"])
		})
	}
}

func TestAccessLogAborted(t *testing.T) {
	var buf bytes.Buffer
	h := AccessLog(newLogger(&buf))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	assert.PanicsWithValue(t, http.ErrAbortHandler, func() {
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
	records := logRecords(t, &buf)
	require.Len(t, records, 1)
	assert.Equal(t, 0.0, records[0]["status"], "no status was sent")
	assert.Equal(t, true, records[0]["aborted"])
}

func TestRecovererNoPanic(t *testing.T) {
	var buf bytes.Buffer
	h := Recoverer(newLogger(&buf))(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte("created"))
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/articles", nil))

	assert.Equal(t, http.StatusCreated, rec.Code)
	assert.Equal(t, "created", rec.Body.String())
	assert.Empty(t, buf.String(), "nothing should be logged without a panic")
}

func TestRecovererAbortHandler(t *testing.T) {
	tests := []struct {
		name string
		v    error
	}{
		{name: "abort handler", v: http.ErrAbortHandler},
		{name: "wrapped", v: fmt.Errorf("stream: %w", http.ErrAbortHandler)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			h := Recoverer(newLogger(&buf))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
				panic(tt.v)
			}))
			assert.PanicsWithValue(t, tt.v, func() {
				h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
			})
			assert.Empty(t, buf.String())
		})
	}
}

func TestTimeout(t *testing.T) {
	tests := []struct {
		name    string
		d       time.Duration
		wait    bool  // 处理器是否等到 ctx 结束
		wantErr error // 处理器返回后 ctx 的错误
	}{
		{name: "deadline exceeded", d: 20 * time.Millisecond, wait: true, wantErr: context.DeadlineExceeded},
		{name: "canceled after return", d: time.Second, wait: false, wantErr: context.Canceled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// 外层 ctx 兜底，Timeout 不生效时测试也不会一直阻塞
			parent, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()

			var ctx context.Context
			h := Timeout(tt.d)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
				ctx = r.Context()
				deadline, ok := ctx.Deadline()
				assert.True(t, ok)
				assert.WithinDuration(t, time.Now().Add(tt.d), deadline, time.Second)
				if tt.wait {
					<-ctx.Done()
				}
			}))
			h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequestWithContext(parent, http.MethodGet, "/", nil))

			require.NotNil(t, ctx)
			assert.ErrorIs(t, ctx.Err(), tt.wantErr)
			assert.NoError(t, parent.Err(), "the deadline set by Timeout should be reached first")
		})
	}
}
