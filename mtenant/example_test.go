package mtenant_test

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"

	"github.com/qq1060656096/drugox/mtenant"
)

// 从请求头识别租户 ID，Required 为 true 时识别不出返回 400。
func ExampleMiddleware() {
	mw := mtenant.Middleware([]mtenant.Resolver{mtenant.Header("X-Tenant-ID")}, mtenant.Required(true))
	h := mw(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 本包只提取 ID；ID 对应哪个库、能不能访问由业务决定
		id, _ := mtenant.ID(r.Context())
		fmt.Fprintf(w, "tenant=%s", id)
	}))

	for _, id := range []string{"acme", "", "bad id!"} {
		req := httptest.NewRequest(http.MethodGet, "/orders", nil)
		if id != "" {
			req.Header.Set("X-Tenant-ID", id)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		fmt.Println(rec.Code, strings.TrimSpace(rec.Body.String()))
	}
	// Output:
	// 200 tenant=acme
	// 400 mtenant: not found
	// 400 mtenant: invalid id
}

// 从配置构造识别链：按顺序尝试，第一个识别出的生效。
func ExampleFromConfig() {
	resolvers, err := mtenant.FromConfig(mtenant.Config{
		Resolvers:  []string{"subdomain", "header"},
		BaseDomain: "example.com",
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	h := mtenant.Middleware(resolvers)(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, err := mtenant.ID(r.Context())
		fmt.Printf("%q %v\n", id, err)
	}))

	// 子域名优先：acme.example.com → acme
	req := httptest.NewRequest(http.MethodGet, "http://acme.example.com/orders", nil)
	req.Header.Set("X-Tenant-ID", "globex")
	h.ServeHTTP(httptest.NewRecorder(), req)

	// 子域名识别不出时用请求头（header 默认 X-Tenant-ID）
	req = httptest.NewRequest(http.MethodGet, "http://example.com/orders", nil)
	req.Header.Set("X-Tenant-ID", "globex")
	h.ServeHTTP(httptest.NewRecorder(), req)

	// Required 默认 false：都识别不出时直接放行，ctx 里没有租户 ID
	req = httptest.NewRequest(http.MethodGet, "http://example.com/orders", nil)
	h.ServeHTTP(httptest.NewRecorder(), req)
	// Output:
	// "acme" <nil>
	// "globex" <nil>
	// "" mtenant: not found
}

// 业务用整数做租户 ID 时用 IDInt64 取：只认规范写法的正整数，7 和 007 不会被当成同一个租户。
func ExampleIDInt64() {
	for _, id := range []string{"1024", "007", "acme"} {
		n, err := mtenant.IDInt64(mtenant.WithID(context.Background(), id))
		fmt.Println(n, err)
	}
	// Output:
	// 1024 <nil>
	// 0 mtenant: invalid id "007": not a positive integer
	// 0 mtenant: invalid id "acme": not a positive integer
}

// 配置写错时，Validate（FromConfig 也会调用它）一次返回所有错误。
func ExampleConfig_Validate() {
	err := mtenant.Config{Resolvers: []string{"subdomain", "path", "cookie"}}.Validate()
	fmt.Println(err)
	// Output:
	// tenant.base_domain: mtenant: required by the subdomain resolver
	// tenant.path_segment: mtenant: must be >= 1 for the path resolver, got 0
	// tenant.resolvers[2]: mtenant: unknown resolver "cookie"
}
