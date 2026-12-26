package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/roles/service"
)

// 响应里的业务错误码，状态码都是 409。
const (
	codeCodeTaken   = "ROLE_CODE_TAKEN"   // 编码已经被用了
	codeNotEditable = "ROLE_NOT_EDITABLE" // 不是自定义角色，不能改、不能删
	codeInUse       = "ROLE_IN_USE"       // 还有账号分着这个角色
)

// HTTP 是角色模块给租户管理员用的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /tenant/roles          全部角色，不分页
//	POST   /tenant/roles          新建自定义角色，响应 201
//	GET    /tenant/roles/{id}     取一个
//	PUT    /tenant/roles/{id}     整体替换自定义角色
//	DELETE /tenant/roles/{id}     删除自定义角色，响应 204
//
// 路径在 /tenant 下：这些是当前租户管自己账户的接口。都只管当前租户的角色，别家的角色和不存在的一样响应 404。
// 租户从请求的 ctx 里取，要挂在鉴权中间件和 RequireAdmin 后面用。
type HTTP struct {
	svc *service.RoleService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.RoleService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/tenant/roles", mhttpx.Handle(h.list))
	r.Post("/tenant/roles", mhttpx.Handle(h.create))
	r.Get("/tenant/roles/{id}", mhttpx.Handle(h.get))
	r.Put("/tenant/roles/{id}", mhttpx.Handle(h.update))
	r.Delete("/tenant/roles/{id}", mhttpx.Handle(h.delete))
}

// list 处理 GET /tenant/roles。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	out, err := h.svc.ListRoles(r.Context())
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// get 处理 GET /tenant/roles/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetRole(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// create 处理 POST /tenant/roles：成功时响应 201 和新角色，Location 头是新角色的地址。
func (h *HTTP) create(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateRoleInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.CreateRole(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/tenant/roles/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// update 处理 PUT /tenant/roles/{id}：整体替换，响应修改后的角色。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	var in service.UpdateRoleInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID = id
	out, err := h.svc.UpdateRole(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /tenant/roles/{id}：成功时响应 204，没有响应体。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteRole(r.Context(), id); err != nil {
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

// httpError 把 service 返回的错误转成 HTTP 错误：
//
//   - 当前租户没有这个角色，响应 404；
//   - 编码被占、不能改删、还分给账号，响应 409，业务错误码见上面的常量；
//   - 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	conflict := func(code, detail string) error { return mhttpx.NewError(http.StatusConflict, code, detail) }
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Role not found"))
	case errors.Is(err, biz.ErrCodeTaken):
		return conflict(codeCodeTaken, mlang.T(ctx, "Role code is already taken"))
	case errors.Is(err, biz.ErrNotEditable):
		return conflict(codeNotEditable, mlang.T(ctx, "Only custom roles can be changed or deleted"))
	case errors.Is(err, biz.ErrInUse):
		return conflict(codeInUse, mlang.T(ctx, "The role is still assigned to employees, remove it from them first"))
	}
	return err
}
