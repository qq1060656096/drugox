//drugox:file http

package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/service"
)

// HTTP 是本模块的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /products          分页列出：?page=1&size=20
//	GET    /products/{id}     取一条
//	POST   /products          新建，响应 201
//	PUT    /products/{id}     整体替换
//	DELETE /products/{id}     删除，响应 204
//
// 请求体、响应体就是 service 的 Input 和 Output（如 service.CreateProductInput、service.ProductOutput）。
// 请求体只用 mhttpx.ReadJSON 解码，校验在 biz 里做；
// 校验失败返回的 *mvalid.Error 由 mhttpx.WriteError 写成 422，错误的转换见 httpError。
type HTTP struct {
	svc *service.ProductService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.ProductService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/products", mhttpx.Handle(h.list))
	r.Post("/products", mhttpx.Handle(h.create))
	r.Get("/products/{id}", mhttpx.Handle(h.get))
	r.Put("/products/{id}", mhttpx.Handle(h.update))
	r.Delete("/products/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /products?page=1&size=20。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	var (
		in  service.ListProductInput
		err error
	)
	if in.Page, err = queryInt(r, "page"); err != nil {
		return err
	}
	if in.Size, err = queryInt(r, "size"); err != nil {
		return err
	}
	out, err := h.svc.ListProduct(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// get 处理 GET /products/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetProduct(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// create 处理 POST /products：成功时响应 201 和新记录，Location 头是新记录的地址。
func (h *HTTP) create(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateProductInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.CreateProduct(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/products/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// update 处理 PUT /products/{id}：整体替换，响应修改后的记录。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	var in service.UpdateProductInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID = id
	out, err := h.svc.UpdateProduct(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /products/{id}：成功时响应 204，没有响应体。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteProduct(r.Context(), id); err != nil {
		return httpError(r.Context(), err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// parseID 解析路径参数 id，不是正整数或超出 int64 时返回 400。
func parseID(r *http.Request) (uint64, error) {
	// 位数取 63：ID 在库里是有符号的 64 位整数，再大的数驱动传不进去
	id, err := strconv.ParseUint(chi.URLParam(r, "id"), 10, 63)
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

// httpError 把 service 返回的错误转成 HTTP 错误：记录不存在响应 404；
// 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	if errors.Is(err, biz.ErrNotFound) {
		return mhttpx.NotFound(mlang.T(ctx, "Record not found"))
	}
	return err
}
