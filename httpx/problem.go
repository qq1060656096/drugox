package httpx

import (
	"encoding/json"
	"net/http"

	"github.com/qq1060656096/drugox/mlang"
)

// Problem 是 RFC 9457 定义的错误响应（problem details），
// 另外加了 code、errors、request_id 三个扩展字段。
type Problem struct {
	// Type 是标识错误类型的 URI，为空时是 "about:blank"。
	Type string `json:"type"`
	// Title 是错误类型的简短说明，为空时是翻译后的 HTTP 状态文本，如 "Not Found"。
	Title string `json:"title"`
	// Status 是 HTTP 状态码，为 0 时是 500。
	Status int `json:"status"`
	// Detail 是这次错误的具体说明，给客户端看，需要调用方翻译。
	Detail string `json:"detail,omitempty"`
	// Instance 标识这次出错的请求，为空时是请求路径。
	Instance string `json:"instance,omitempty"`
	// Code 是业务错误码，扩展字段。
	Code string `json:"code,omitempty"`
	// Errors 是字段校验错误，扩展字段。
	Errors []FieldError `json:"errors,omitempty"`
	// RequestID 是请求 ID，为空时从 ctx 里取（见 RequestID 中间件），扩展字段。
	RequestID string `json:"request_id,omitempty"`
}

// FieldError 是一个字段的校验错误。
type FieldError struct {
	// Field 是字段路径，用 json 标签名，嵌套字段如 author.name、items[0].sku。
	Field string `json:"field"`
	// Rule 是没通过的校验规则（validator 的 tag），如 required。
	Rule string `json:"rule"`
	// Message 是已翻译的提示语。
	Message string `json:"message"`
}

// WriteProblem 把 p 写成 application/problem+json 响应，先按 Problem 各字段的说明填充默认值。
// 401 响应必须带 WWW-Authenticate 头（RFC 9110），响应头里还没有时设为 "Bearer"。
func WriteProblem(w http.ResponseWriter, r *http.Request, p Problem) {
	ctx := r.Context()
	if p.Status == 0 {
		p.Status = http.StatusInternalServerError
	}
	if p.Type == "" {
		p.Type = "about:blank"
	}
	if p.Title == "" {
		// 状态文本不是字面量，提取工具扫不到，对应的翻译手写在 translations 里
		p.Title = mlang.T(ctx, http.StatusText(p.Status))
	}
	if p.Instance == "" {
		p.Instance = r.URL.Path
	}
	if p.RequestID == "" {
		p.RequestID = RequestIDFromContext(ctx)
	}

	b, _ := json.Marshal(p) // Problem 只有字符串和整数，序列化不会失败
	if p.Status == http.StatusUnauthorized && w.Header().Get("WWW-Authenticate") == "" {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.Header().Set("Content-Type", "application/problem+json")
	w.WriteHeader(p.Status)
	_, _ = w.Write(b)
}
