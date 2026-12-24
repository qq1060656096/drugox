package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/service"
)

// HTTP 是商品模块的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /goods          分页列出：?page=1&size=20
//	GET    /goods/{id}     取一个
//	POST   /goods          新建，响应 201
//	PUT    /goods/{id}     整体替换
//	DELETE /goods/{id}     删除，响应 204
//
// 都只管当前租户的商品，别家的商品和不存在的一样响应 404。租户从请求的 ctx 里取，要挂在鉴权中间件后面用。
//
// 请求体、响应体就是 service 的 Input 和 Output（如 service.CreateGoodsInput、service.GoodsOutput）。
// 请求体只用 mhttpx.ReadJSON 解码，校验在 biz 里做；
// 校验失败返回的 *mvalid.Error 由 mhttpx.WriteError 写成 422，错误的转换见 httpError。
type HTTP struct {
	svc *service.GoodsService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.GoodsService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册商品模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/goods", mhttpx.Handle(h.list))
	r.Post("/goods", mhttpx.Handle(h.create))
	r.Get("/goods/{id}", mhttpx.Handle(h.get))
	r.Put("/goods/{id}", mhttpx.Handle(h.update))
	r.Delete("/goods/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /goods?page=1&size=20。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	var (
		in  service.ListGoodsInput
		err error
	)
	if in.Page, err = queryInt(r, "page"); err != nil {
		return err
	}
	if in.Size, err = queryInt(r, "size"); err != nil {
		return err
	}
	out, err := h.svc.ListGoods(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// get 处理 GET /goods/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetGoods(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// create 处理 POST /goods：成功时响应 201 和新商品，Location 头是新商品的地址。
func (h *HTTP) create(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateGoodsInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.CreateGoods(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/goods/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// update 处理 PUT /goods/{id}：整体替换，响应修改后的商品。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	var in service.UpdateGoodsInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID = id
	out, err := h.svc.UpdateGoods(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /goods/{id}：成功时响应 204，没有响应体。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteGoods(r.Context(), id); err != nil {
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

// httpError 把 service 返回的错误转成 HTTP 错误：当前租户没有这个商品响应 404；
// 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
// ctx 里没有租户也是 500：接口都挂在鉴权后面，走到这里还没有租户是程序的错。
func httpError(ctx context.Context, err error) error {
	if errors.Is(err, biz.ErrNotFound) {
		return mhttpx.NotFound(mlang.T(ctx, "Goods not found"))
	}
	return err
}
