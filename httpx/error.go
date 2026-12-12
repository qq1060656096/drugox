package httpx

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/qq1060656096/drugox/mlog"
)

// Error 是带 HTTP 状态码的错误，WriteError 把它写成对应状态码的 Problem。
type Error struct {
	// Status 是 HTTP 状态码，应该是 4xx 或 5xx，其他值按 500 处理。
	Status int
	// Code 是业务错误码，写进 Problem 的 code 字段，可以为空。
	Code string
	// Detail 是给客户端看的说明，写进 Problem 的 detail 字段，调用方负责翻译。
	Detail string
	// Err 是内部原因，只写日志，不返回给客户端。
	Err error
}

// NewError 创建状态码为 status、业务错误码为 code、说明为 detail 的 Error。
func NewError(status int, code, detail string) *Error {
	return &Error{Status: status, Code: code, Detail: detail}
}

// BadRequest 创建 400 Error。
func BadRequest(detail string) *Error {
	return NewError(http.StatusBadRequest, "", detail)
}

// Unauthorized 创建 401 Error。
func Unauthorized(detail string) *Error {
	return NewError(http.StatusUnauthorized, "", detail)
}

// Forbidden 创建 403 Error。
func Forbidden(detail string) *Error {
	return NewError(http.StatusForbidden, "", detail)
}

// NotFound 创建 404 Error。
func NotFound(detail string) *Error {
	return NewError(http.StatusNotFound, "", detail)
}

// Conflict 创建 409 Error。
func Conflict(detail string) *Error {
	return NewError(http.StatusConflict, "", detail)
}

// Error 返回包含状态码、业务错误码、说明和内部原因的错误文本，用于日志。
func (e *Error) Error() string {
	var b strings.Builder
	fmt.Fprintf(&b, "httpx: status %d", e.Status)
	if e.Code != "" {
		fmt.Fprintf(&b, " (%s)", e.Code)
	}
	if e.Detail != "" {
		b.WriteString(": " + e.Detail)
	}
	if e.Err != nil {
		b.WriteString(": " + e.Err.Error())
	}
	return b.String()
}

// Unwrap 返回内部原因 Err。
func (e *Error) Unwrap() error {
	return e.Err
}

// ValidationError 是请求数据校验失败的错误，WriteError 把它写成 422 和字段错误列表。
type ValidationError struct {
	// Fields 是每个没通过校验的字段，提示语已翻译。
	Fields []FieldError
}

// Error 返回列出字段和规则的错误文本，如 "httpx: validation failed: name (required), email (email)"。
func (e *ValidationError) Error() string {
	fields := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		fields[i] = f.Field + " (" + f.Rule + ")"
	}
	return "httpx: validation failed: " + strings.Join(fields, ", ")
}

// HandlerFunc 是可以返回错误的处理器，用 Handle 转成 http.HandlerFunc。
type HandlerFunc func(w http.ResponseWriter, r *http.Request) error

// Handle 把 h 转成 http.HandlerFunc：h 返回错误时用 WriteError 写错误响应。
// h 已经开始写响应时不要再返回错误，否则错误响应会接在后面写出。
func Handle(h HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := h(w, r); err != nil {
			WriteError(w, r, err)
		}
	}
}

// WriteJSON 把 v 编码成 JSON，以状态码 status 写出。
// 只在 v 无法编码时返回错误，这时什么都没写，可以直接返回给 Handle 写 500；
// 写响应体的错误（通常是客户端断开）忽略。
func WriteJSON(w http.ResponseWriter, status int, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("httpx: encode json: %w", err)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(b)
	return nil
}

// WriteError 把 err 写成 Problem 响应：
//
//   - *Error：用它的状态码、业务错误码和说明；
//   - *ValidationError：422，errors 是字段错误列表；
//   - 其他错误：500，响应里不带任何错误信息。
//
// 用 errors.As 判断，包装过的错误也可以。5xx 用 slog.ErrorContext 记录 err，
// 4xx 的 *Error 带内部原因时用 slog.DebugContext 记录。
func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	ctx := r.Context()
	p := Problem{Status: http.StatusInternalServerError}

	var (
		he *Error
		ve *ValidationError
	)
	switch {
	case errors.As(err, &he):
		if he.Status >= 400 && he.Status <= 599 {
			p.Status = he.Status
		}
		p.Code = he.Code
		p.Detail = he.Detail
	case errors.As(err, &ve):
		p.Status = http.StatusUnprocessableEntity
		p.Errors = ve.Fields
	}

	attrs := []any{mlog.Err(err), slog.String("method", r.Method), slog.String("path", r.URL.Path)}
	switch {
	case p.Status >= 500:
		slog.ErrorContext(ctx, "http request failed", attrs...)
	case he != nil && he.Err != nil:
		slog.DebugContext(ctx, "http request failed", attrs...)
	}
	WriteProblem(w, r, p)
}
