package mhttpx_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing/fstest"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
)

// 处理器直接 return 错误，Handle 把它写成 RFC 9457 的 problem JSON。
func ExampleHandle() {
	h := mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		id := r.URL.Query().Get("id")
		if id != "1" {
			// 给客户端看的说明用 mlang.T 写英文原文，ctx 里有 Translator 时会翻译
			return mhttpx.NotFound(mlang.T(r.Context(), "Article not found"))
		}
		return mhttpx.WriteJSON(w, http.StatusOK, map[string]string{"id": id, "title": "Hello"})
	})

	for _, target := range []string{"/articles?id=1", "/articles?id=2"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
		fmt.Println(strings.TrimSpace(rec.Body.String()))
	}
	// Output:
	// 200 application/json
	// {"id":"1","title":"Hello"}
	// 404 application/problem+json
	// {"type":"about:blank","title":"Not Found","status":404,"detail":"Article not found","instance":"/articles"}
}

// Decode 绑定 JSON 请求体并按 validate 标签校验：请求体有问题返回 400，校验失败返回 422 和字段错误列表。
func ExampleDecode() {
	type createInput struct {
		Title  string `json:"title" validate:"required,max=200"`
		Status string `json:"status" validate:"omitempty,oneof=draft published"`
	}
	h := mhttpx.Handle(func(w http.ResponseWriter, r *http.Request) error {
		in, err := mhttpx.Decode[createInput](r)
		if err != nil {
			return err
		}
		return mhttpx.WriteJSON(w, http.StatusCreated, in)
	})

	for _, body := range []string{
		`{"title":"Hello"}`,
		`{"status":"archived"}`,           // 校验失败
		`{"title":"Hello","author":"me"}`, // 未知字段
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/articles", strings.NewReader(body)))
		fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	// Output:
	// 201 {"title":"Hello","status":""}
	// 422 {"type":"about:blank","title":"Unprocessable Entity","status":422,"instance":"/articles","errors":[{"field":"title","rule":"required","message":"title is required"},{"field":"status","rule":"oneof","message":"status must be one of: draft, published"}]}
	// 400 {"type":"about:blank","title":"Bad Request","status":400,"detail":"Request body contains unknown field author","instance":"/articles"}
}

// *Error 用它的状态码、业务错误码和说明；其他错误一律 500，响应里不带错误信息（详情用 slog 记录）。
func ExampleWriteError() {
	req := httptest.NewRequest(http.MethodPost, "/orders/7/pay", nil)

	e := mhttpx.Conflict("Order already paid")
	e.Code = "order.already_paid" // 业务错误码，写进 code 字段
	rec := httptest.NewRecorder()
	mhttpx.WriteError(rec, req, e)
	fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))

	rec = httptest.NewRecorder()
	mhttpx.WriteError(rec, req, errors.New("payment gateway: connection refused"))
	fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	// Output:
	// 409 {"type":"about:blank","title":"Conflict","status":409,"detail":"Order already paid","instance":"/orders/7/pay","code":"order.already_paid"}
	// 500 {"type":"about:blank","title":"Internal Server Error","status":500,"instance":"/orders/7/pay"}
}

// 挂静态文件目录：目录返回里面的 index.html，文件不存在时返回 Problem。
// 项目里 fsys 用嵌入的文件（embed.FS 加 fs.Sub）或磁盘目录（os.DirFS），这里用内存里的文件代替。
func ExampleStatic() {
	fsys := fstest.MapFS{
		"index.html": {Data: []byte("<h1>Hello</h1>")},
		"a.css":      {Data: []byte("body{}")},
	}
	mux := http.NewServeMux()
	mux.Handle("/static/", mhttpx.Static("/static/", fsys))

	for _, target := range []string{"/static/", "/static/a.css", "/static/none.js"} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
		fmt.Println(rec.Code, rec.Header().Get("Content-Type"))
		fmt.Println(rec.Body.String())
	}
	// Output:
	// 200 text/html; charset=utf-8
	// <h1>Hello</h1>
	// 200 text/css; charset=utf-8
	// body{}
	// 404 application/problem+json
	// {"type":"about:blank","title":"Not Found","status":404,"instance":"/static/none.js"}
}

// 鉴权：BearerAuthenticator 只是示例，令牌怎么签发、怎么校验由业务决定。
func ExampleBearerAuthenticator() {
	auth := mhttpx.BearerAuthenticator(func(ctx context.Context, token string) (*mhttpx.Account, error) {
		if token != "secret-token" {
			return nil, mhttpx.ErrUnauthenticated
		}
		return &mhttpx.Account{ID: "42", TenantID: "acme"}, nil
	})
	me := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, _ := mhttpx.AccountFromContext(r.Context())
		_, _ = fmt.Fprintf(w, "user=%s tenant=%s", p.ID, p.TenantID)
	})
	h := mhttpx.Authenticate(auth)(mhttpx.RequireAuth(me))

	for _, authorization := range []string{"Bearer secret-token", "Bearer wrong", ""} {
		req := httptest.NewRequest(http.MethodGet, "/me", nil)
		if authorization != "" {
			req.Header.Set("Authorization", authorization)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			fmt.Println(rec.Code, rec.Body.String())
		} else {
			// 401 都带 WWW-Authenticate 头
			fmt.Println(rec.Code, rec.Header().Get("WWW-Authenticate"))
		}
	}
	// Output:
	// 200 user=42 tenant=acme
	// 401 Bearer error="invalid_token"
	// 401 Bearer
}
