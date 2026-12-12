package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/profiles/saas/internal/infra/tenantdb"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/service"
)

// HTTP 是文章的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /articles          分页列出文章：?page=1&size=20
//	GET    /articles/{id}     取一篇文章（缓存 5 分钟）
//	POST   /articles          新建文章，响应 201
//	PUT    /articles/{id}     整体替换文章
//	DELETE /articles/{id}     删除文章，响应 204
//
// 请求体、响应体就是 service 的输入输出类型。请求体只用 mhttpx.ReadJSON 解码，校验在 service 里做；
// 校验失败返回的 *mvalid.Error 由 mhttpx.WriteError 写成 422，biz.ErrNotFound 转成 404。
// 请求的租户由 app 的租户中间件从请求头 x-tenant-id 取出放进 ctx（没有时响应 400）；租户没有租户库时
// data 层返回 tenantdb.ErrUnknownTenant，转成 400。
type HTTP struct {
	svc *service.ArticleService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.ArticleService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册文章的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/articles", mhttpx.Handle(h.list))
	r.Post("/articles", mhttpx.Handle(h.create))
	r.Get("/articles/{id}", mhttpx.Handle(h.get))
	r.Put("/articles/{id}", mhttpx.Handle(h.update))
	r.Delete("/articles/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /articles?page=1&size=20。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	var (
		q   service.ListQuery
		err error
	)
	if q.Page, err = queryInt(r, "page"); err != nil {
		return err
	}
	if q.Size, err = queryInt(r, "size"); err != nil {
		return err
	}
	out, err := h.svc.List(r.Context(), q)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// get 处理 GET /articles/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.Get(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// create 处理 POST /articles：成功时响应 201 和新文章，Location 头是新文章的地址。
func (h *HTTP) create(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.Create(r.Context(), in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/articles/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// update 处理 PUT /articles/{id}：整体替换文章，响应修改后的文章。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	var in service.UpdateInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	out, err := h.svc.Update(r.Context(), id, in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /articles/{id}：成功时响应 204，没有响应体。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	if err := h.svc.Delete(r.Context(), id); err != nil {
		return httpError(r.Context(), err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// parseID 解析路径参数 id，不是正整数时返回 400。
func parseID(r *http.Request) (uint64, error) {
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 64)
	if err != nil || id == 0 {
		return 0, mhttpx.BadRequest(mlang.T(r.Context(), "Invalid ID"))
	}
	return id, nil
}

// queryInt 读取整数查询参数 name，没传时返回 0，不是整数时返回 400。
func queryInt(r *http.Request, name string) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0, mhttpx.BadRequest(mlang.T(r.Context(), "Query parameter {{.Name}} must be an integer", map[string]any{"Name": name}))
	}
	return n, nil
}

// httpError 把 service 返回的错误转成 HTTP 错误：文章不存在响应 404，租户不存在响应 400，
// 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Record not found"))
	case errors.Is(err, tenantdb.ErrUnknownTenant):
		e := mhttpx.BadRequest(mlang.T(ctx, "Unknown tenant"))
		e.Err = err // 原错误只写进日志
		return e
	}
	return err
}
