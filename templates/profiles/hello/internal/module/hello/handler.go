package hello

import (
	"cmp"
	"net/http"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

// getQuery 是 GET /hello 的查询参数。
type getQuery struct {
	// Name 是要问候的名字，为空时用 World。
	Name string `json:"name" validate:"omitempty,max=64"`
}

// getResponse 是 GET /hello 的响应体。
type getResponse struct {
	// Message 是翻译成当前语言的问候语。
	Message string `json:"message"`
}

// handleGet 处理 GET /hello?name=World，返回 {"message":"Hi, World!"}，中文是“你好，World！”。
// 语言由请求决定：查询参数 ?lang=、cookie lang、请求头 X-Language 或 Accept-Language，
// 都没有时用配置里的 lang.default_language。
func handleGet(w http.ResponseWriter, r *http.Request) error {
	q := getQuery{Name: r.URL.Query().Get("name")}
	if err := mvalid.Validate(r.Context(), q); err != nil {
		return err // 校验失败响应 422 和字段错误列表
	}
	msg := mlang.T(r.Context(), "Hi, {{.Name}}!", map[string]any{"Name": cmp.Or(q.Name, "World")})
	return mhttpx.WriteJSON(w, http.StatusOK, getResponse{Message: msg})
}
