package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/service"
)

// HTTP 是馆藏的 HTTP 接口，请求体、响应体是 service 的输入和输出类型：
//
//	GET    /books          分页列出：?page=1&size=20
//	POST   /books          登记，响应 201；ISBN 已登记时响应 409，不覆盖原书
//	GET    /books/{id}     取一本
//	PUT    /books/{id}     修改书名和册数
//	DELETE /books/{id}     删除，响应 204；有册数借出未还时响应 409
type HTTP struct {
	svc *service.BookService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.BookService) *HTTP { return &HTTP{svc: svc} }

// Routes 在 r 上注册接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/books", mhttpx.Handle(h.list))
	r.Post("/books", mhttpx.Handle(h.register))
	r.Get("/books/{id}", mhttpx.Handle(h.get))
	r.Put("/books/{id}", mhttpx.Handle(h.update))
	r.Delete("/books/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /books。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	var in service.ListBookInput
	var err error
	if in.Page, err = QueryInt(r, "page"); err != nil {
		return err
	}
	if in.Size, err = QueryInt(r, "size"); err != nil {
		return err
	}
	out, err := h.svc.ListBook(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// register 处理 POST /books。
func (h *HTTP) register(w http.ResponseWriter, r *http.Request) error {
	var in service.RegisterBookInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	out, err := h.svc.RegisterBook(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/books/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// get 处理 GET /books/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := PathID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetBook(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// update 处理 PUT /books/{id}。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := PathID(r)
	if err != nil {
		return err
	}
	var in service.UpdateBookInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID = id
	out, err := h.svc.UpdateBook(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /books/{id}。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := PathID(r)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteBook(r.Context(), id); err != nil {
		return httpError(r.Context(), err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// PathID 解析路径参数 id，不是正整数或超出 int64 时返回 400。借阅、提醒模块的接口也用它。
func PathID(r *http.Request) (uint64, error) {
	// 位数取 63：ID 在库里是有符号的 64 位整数，再大的数驱动传不进去
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 63)
	if err != nil || id == 0 {
		return 0, mhttpx.BadRequest(mlang.T(r.Context(), "Invalid ID"))
	}
	return id, nil
}

// QueryInt 读取整数查询参数 name，没传时返回 0，不是整数时返回 400。
func QueryInt(r *http.Request, name string) (int, error) {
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

// httpError 把 service 返回的错误转成 HTTP 错误；*mvalid.Error 由 mhttpx.WriteError 写成 422。
func httpError(ctx context.Context, err error) error {
	if dup, ok := errors.AsType[*biz.DuplicateError](err); ok {
		return mhttpx.Conflict(mlang.T(ctx, "ISBN {{.ISBN}} is already registered as book {{.ID}}", map[string]any{"ISBN": dup.ISBN, "ID": dup.ID}))
	}
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found"))
	case errors.Is(err, biz.ErrOnLoan):
		return mhttpx.Conflict(mlang.T(ctx, "Some copies of the book are on loan"))
	case errors.Is(err, idb.ErrUnknownTenant):
		return mhttpx.BadRequest(idb.TenantMessage(ctx, err))
	}
	return err
}
