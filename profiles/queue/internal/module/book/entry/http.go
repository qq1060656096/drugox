package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

// HTTP 是图书的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /books          分页列出图书：?page=1&size=20
//	GET    /books/{id}     取一本书
//	POST   /books/import   批量提交导入，响应 202
//	PUT    /books/{id}     更新书名
//	DELETE /books/{id}     删除图书，响应 204
//
// 请求体、响应体就是 service 的输入输出类型。请求体只用 mhttpx.ReadJSON 解码，校验在 service 里做；
// 校验失败返回的 *mvalid.Error 由 mhttpx.WriteError 写成 422，biz.ErrNotFound 转成 404。
type HTTP struct {
	svc *service.BookService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.BookService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册图书的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/books", mhttpx.Handle(h.list))
	r.Post("/books/import", mhttpx.Handle(h.importBooks))
	r.Get("/books/{id}", mhttpx.Handle(h.get))
	r.Put("/books/{id}", mhttpx.Handle(h.update))
	r.Delete("/books/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /books?page=1&size=20。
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

// get 处理 GET /books/{id}。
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

// importBooks 只等待消息写入队列，不等待消费者入库。
func (h *HTTP) importBooks(w http.ResponseWriter, r *http.Request) error {
	var in []service.ImportInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	out, err := h.svc.Import(r.Context(), in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusAccepted, out)
}

// update 处理 PUT /books/{id}：更新书名，响应修改后的图书。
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

// delete 处理 DELETE /books/{id}：成功时响应 204，没有响应体。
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

// httpError 把 service 返回的错误转成 HTTP 错误：图书不存在响应 404，
// 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	if errors.Is(err, mqueue.ErrMessageTooLarge) {
		return mhttpx.BadRequest(mlang.T(ctx, "Import message too large"))
	}
	if errors.Is(err, biz.ErrNotFound) {
		return mhttpx.NotFound(mlang.T(ctx, "Record not found"))
	}
	return err
}
