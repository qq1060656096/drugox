package mhttpx

import (
	"bufio"
	"context"
	"crypto/rand"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/qq1060656096/drugox/mlog"
)

// requestIDHeader 是传递请求 ID 的请求头和响应头。
const requestIDHeader = "X-Request-ID"

// maxRequestIDLen 是请求头里请求 ID 的最大长度。
const maxRequestIDLen = 128

// requestIDKey 是 ctx 里保存请求 ID 的 key。
type requestIDKey struct{}

// RequestID 是请求 ID 中间件：请求头 X-Request-ID 合法（1~128 个字符，只包含 A-Z、a-z、0-9、
// -、_、.）时沿用，否则用 crypto/rand.Text 生成；写回响应头 X-Request-ID，放进 ctx
// （用 RequestIDFromContext 取），并用 mlog.WithAttrs 加上日志字段 request_id。
func RequestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get(requestIDHeader)
		if !validRequestID(id) {
			id = rand.Text()
		}
		w.Header().Set(requestIDHeader, id)
		ctx := context.WithValue(r.Context(), requestIDKey{}, id)
		ctx = mlog.WithAttrs(ctx, slog.String("request_id", id))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequestIDFromContext 返回 RequestID 中间件放进 ctx 的请求 ID，没有时返回空字符串。
func RequestIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// validRequestID 判断 id 能否作为请求 ID：长度 1~128，只包含 A-Z、a-z、0-9、-、_、.。
func validRequestID(id string) bool {
	if id == "" || len(id) > maxRequestIDLen {
		return false
	}
	for _, c := range []byte(id) {
		switch {
		case 'a' <= c && c <= 'z', 'A' <= c && c <= 'Z', '0' <= c && c <= '9', c == '-', c == '_', c == '.':
		default:
			return false
		}
	}
	return true
}

// AccessLog 返回访问日志中间件：每个请求处理完后用 l 记录一条 Info 日志，
// 字段有 method、path、status、bytes、duration，还有处理请求时用 WithLogAttrs 加的字段。
// 处理器 panic（包括用 http.ErrAbortHandler 中断连接）时也记录，加上 aborted=true，还没写响应的 status 是 0。
//
// 处理时间超过 http.Server 的 WriteTimeout 时，写期限已过，客户端收不到完整的响应，这条日志改用 Warn 级别，
// 加上 write_timeout_exceeded=true。处理器用 http.ResponseController 改过写期限或接管了连接的除外。
//
// request_id 等请求字段从 ctx 里取（见 RequestID 和 mlog.WithAttrs），
// l 要用 mlog 包创建的 logger 才会带上；AccessLog 要放在 RequestID 之后。
// l 为 nil 时用 slog.Default()。
func AccessLog(l *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rw := &responseWriter{ResponseWriter: w}
			r, added := collectLogAttrs(r)
			aborted := true
			defer func() { // 不 recover，panic 继续往上抛，由 net/http 中断连接
				level, duration := slog.LevelInfo, time.Since(start)
				attrs := []slog.Attr{
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
					slog.Int("status", rw.status),
					slog.Int64("bytes", rw.bytes),
					slog.Duration("duration", duration),
				}
				if aborted {
					attrs = append(attrs, slog.Bool("aborted", true))
				}
				if d := writeTimeout(r); d > 0 && duration > d && !rw.ownDeadline {
					level = slog.LevelWarn
					attrs = append(attrs, slog.Bool("write_timeout_exceeded", true))
				}
				logger(l).LogAttrs(r.Context(), level, "http request", append(attrs, added()...)...)
			}()
			next.ServeHTTP(rw, r)
			aborted = false
			if rw.status == 0 { // 处理器什么都没写，net/http 会写 200
				rw.status = http.StatusOK
			}
		})
	}
}

// writeTimeout 返回处理 r 的 http.Server 的 WriteTimeout，没有经过 http.Server（如测试里直接调用）时返回 0。
func writeTimeout(r *http.Request) time.Duration {
	srv, ok := r.Context().Value(http.ServerContextKey).(*http.Server)
	if !ok {
		return 0
	}
	return srv.WriteTimeout
}

// Recoverer 返回 panic 恢复中间件：捕获 panic，用 l 记录 panic 值、类型和堆栈（mlog.Recovered），
// 带上处理请求时用 WithLogAttrs 加的字段。还没写响应时写 500 Problem；已经开始写响应时改抛 http.ErrAbortHandler，
// 让 net/http 中断连接，客户端因此知道响应没传完。http.ErrAbortHandler 本身是中止请求的约定，不记录，继续往上抛。
// l 为 nil 时用 slog.Default()。
func Recoverer(l *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			rw := &responseWriter{ResponseWriter: w}
			r, added := collectLogAttrs(r)
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				logger(l).LogAttrs(r.Context(), slog.LevelError, "http handler panic", append([]slog.Attr{
					mlog.Recovered(v),
					slog.String("method", r.Method),
					slog.String("path", r.URL.Path),
				}, added()...)...)
				if rw.wroteHeader {
					panic(http.ErrAbortHandler)
				}
				WriteProblem(rw, r, Problem{Status: http.StatusInternalServerError})
			}()
			next.ServeHTTP(rw, r)
		})
	}
}

// errorLogKey 是 ErrorLog 放进 ctx 的 logger 的 key。
type errorLogKey struct{}

// ErrorLog 返回中间件：把 l 放进请求的 ctx，之后的 WriteError（包括 Handle 出错时）用它记录错误日志。
// 没装这个中间件或 l 为 nil 时 WriteError 用 slog.Default()。用它就不用为了 WriteError 改进程的默认 logger。
func ErrorLog(l *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		if l == nil {
			return next
		}
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), errorLogKey{}, l)))
		})
	}
}

// errorLogger 返回 ErrorLog 放进 ctx 的 logger，没有时返回 slog.Default()。
func errorLogger(ctx context.Context) *slog.Logger {
	if l, ok := ctx.Value(errorLogKey{}).(*slog.Logger); ok {
		return l
	}
	return slog.Default()
}

// Timeout 返回给请求 ctx 设置 d 后截止的中间件。只设置截止时间，不中断处理器，
// 处理器和它调用的数据库、Redis 等操作要通过 ctx 感知超时。
func Timeout(d time.Duration) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ctx, cancel := context.WithTimeout(r.Context(), d)
			defer cancel()
			next.ServeHTTP(w, r.WithContext(ctx))
		})
	}
}

// logger 返回 l，l 为 nil 时返回 slog.Default()。
func logger(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l
}

// responseWriter 包装 http.ResponseWriter，记录状态码和写出的字节数。
//
// 实现了 Unwrap，http.ResponseController 能找到原始的 ResponseWriter；
// 另外实现 http.Flusher 和 http.Hijacker（通过 ResponseController 转给原始的
// ResponseWriter），直接做类型断言的代码也能用。
type responseWriter struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
	ownDeadline bool // 处理器自己改过写期限，或者接管了连接：http.Server 的 WriteTimeout 不再起作用
}

// WriteHeader 记录第一个最终状态码（1xx 信息响应之后还会有最终状态码，101 除外）。
func (w *responseWriter) WriteHeader(code int) {
	if !w.wroteHeader {
		w.status = code
		w.wroteHeader = code >= 200 || code == http.StatusSwitchingProtocols
	}
	w.ResponseWriter.WriteHeader(code)
}

// Write 写响应体并累计字节数，还没写状态码时先写 200。
func (w *responseWriter) Write(b []byte) (int, error) {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	n, err := w.ResponseWriter.Write(b)
	w.bytes += int64(n)
	return n, err
}

// Flush 实现 http.Flusher，还没写状态码时先写 200。原始 ResponseWriter 不支持时什么都不做。
func (w *responseWriter) Flush() {
	if !w.wroteHeader {
		w.WriteHeader(http.StatusOK)
	}
	_ = http.NewResponseController(w.ResponseWriter).Flush()
}

// Hijack 实现 http.Hijacker，原始 ResponseWriter 不支持时返回 http.ErrNotSupported。
func (w *responseWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, buf, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.ownDeadline = true
	}
	return conn, buf, err
}

// SetWriteDeadline 供 http.ResponseController 使用，转给原始的 ResponseWriter，并记下处理器改过写期限。
func (w *responseWriter) SetWriteDeadline(deadline time.Time) error {
	err := http.NewResponseController(w.ResponseWriter).SetWriteDeadline(deadline)
	if err == nil {
		w.ownDeadline = true
	}
	return err
}

// Unwrap 返回原始的 ResponseWriter，供 http.ResponseController 使用。
func (w *responseWriter) Unwrap() http.ResponseWriter {
	return w.ResponseWriter
}
