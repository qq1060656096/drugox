package entry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/employees/service"
)

// 响应里的业务错误码。
const (
	codeLoginNameTaken   = "LOGIN_NAME_TAKEN"   // 409：登录名已经被用了
	codeCannotChangeSelf = "CANNOT_CHANGE_SELF" // 409：停用、删除、改角色的对象是自己
	codeAdminRequired    = "ADMIN_REQUIRED"     // 403：不是管理员
)

// HTTP 是员工模块给租户管理员用的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	GET    /tenant/employees                分页列出：?page=1&size=20
//	POST   /tenant/employees                新建员工和他的登录账号，响应 201
//	GET    /tenant/employees/{id}           取一个
//	PUT    /tenant/employees/{id}           整体替换姓名、手机号、邮箱、职务
//	DELETE /tenant/employees/{id}           删除员工和账号，响应 204
//	POST   /tenant/employees/{id}/disable   停用
//	POST   /tenant/employees/{id}/enable    启用
//	PUT    /tenant/employees/{id}/roles     整体替换角色：{"role_ids":[1,2]}，空数组是全摘掉
//
// 路径在 /tenant 下：这些是当前租户管自己账户的接口。都只管当前租户的员工，别家的员工和不存在的一样响应 404。
// 租户和操作人从请求的 ctx 里取，要挂在鉴权中间件和 roles.RequireAdmin 后面用。
type HTTP struct {
	svc *service.EmployeeService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.EmployeeService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册本模块的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Get("/tenant/employees", mhttpx.Handle(h.list))
	r.Post("/tenant/employees", mhttpx.Handle(h.create))
	r.Get("/tenant/employees/{id}", mhttpx.Handle(h.get))
	r.Put("/tenant/employees/{id}", mhttpx.Handle(h.update))
	r.Delete("/tenant/employees/{id}", mhttpx.Handle(h.delete))
	r.Post("/tenant/employees/{id}/disable", mhttpx.Handle(h.disable))
	r.Post("/tenant/employees/{id}/enable", mhttpx.Handle(h.enable))
	r.Put("/tenant/employees/{id}/roles", mhttpx.Handle(h.setRoles))
}

// list 处理 GET /tenant/employees?page=1&size=20。
func (h *HTTP) list(w http.ResponseWriter, r *http.Request) error {
	var (
		in  service.ListEmployeesInput
		err error
	)
	if in.Page, err = queryInt(r, "page"); err != nil {
		return err
	}
	if in.Size, err = queryInt(r, "size"); err != nil {
		return err
	}
	out, err := h.svc.ListEmployees(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// get 处理 GET /tenant/employees/{id}。
func (h *HTTP) get(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	out, err := h.svc.GetEmployee(r.Context(), id)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// create 处理 POST /tenant/employees：成功时响应 201 和新员工，Location 头是新员工的地址。
func (h *HTTP) create(w http.ResponseWriter, r *http.Request) error {
	var in service.CreateEmployeeInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err // 请求体有问题响应 400
	}
	out, err := h.svc.CreateEmployee(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/tenant/employees/"+strconv.FormatUint(out.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, out)
}

// update 处理 PUT /tenant/employees/{id}：整体替换，响应修改后的员工。
func (h *HTTP) update(w http.ResponseWriter, r *http.Request) error {
	id, err := parseID(r)
	if err != nil {
		return err
	}
	var in service.UpdateEmployeeInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID = id
	out, err := h.svc.UpdateEmployee(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// delete 处理 DELETE /tenant/employees/{id}：成功时响应 204，没有响应体。
func (h *HTTP) delete(w http.ResponseWriter, r *http.Request) error {
	id, operatorID, err := parseTarget(r)
	if err != nil {
		return err
	}
	if err := h.svc.DeleteEmployee(r.Context(), &service.DeleteEmployeeInput{ID: id, OperatorID: operatorID}); err != nil {
		return httpError(r.Context(), err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// disable 处理 POST /tenant/employees/{id}/disable，响应改完的员工。
func (h *HTTP) disable(w http.ResponseWriter, r *http.Request) error {
	id, operatorID, err := parseTarget(r)
	if err != nil {
		return err
	}
	out, err := h.svc.DisableEmployee(r.Context(), &service.DisableEmployeeInput{ID: id, OperatorID: operatorID})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// enable 处理 POST /tenant/employees/{id}/enable，响应改完的员工。
func (h *HTTP) enable(w http.ResponseWriter, r *http.Request) error {
	id, operatorID, err := parseTarget(r)
	if err != nil {
		return err
	}
	out, err := h.svc.EnableEmployee(r.Context(), &service.EnableEmployeeInput{ID: id, OperatorID: operatorID})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// setRoles 处理 PUT /tenant/employees/{id}/roles：整体替换角色，响应改完的员工。
func (h *HTTP) setRoles(w http.ResponseWriter, r *http.Request) error {
	id, operatorID, err := parseTarget(r)
	if err != nil {
		return err
	}
	var in service.SetEmployeeRolesInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	in.ID, in.OperatorID = id, operatorID
	out, err := h.svc.SetEmployeeRoles(r.Context(), &in)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, out)
}

// parseTarget 返回要改的员工 ID 和操作人的账号 ID。ctx 里没有账号是程序的错，响应 500。
func parseTarget(r *http.Request) (id, operatorID uint64, err error) {
	if id, err = parseID(r); err != nil {
		return 0, 0, err
	}
	account, ok := mhttpx.AccountFromContext(r.Context())
	if !ok {
		return 0, 0, errors.New("employees: no account in the context, put the routes after oauth.RequireLogin")
	}
	if operatorID, err = strconv.ParseUint(account.ID, 10, 63); err != nil {
		return 0, 0, fmt.Errorf("employees: account id in the context: %w", err)
	}
	return id, operatorID, nil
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

// httpError 把 service 返回的错误转成 HTTP 错误：
//
//   - 当前租户没有这个员工、要分的角色里有不存在的，响应 404；
//   - 登录名被占、对自己停用删除改角色，响应 409，业务错误码见上面的常量；
//   - 操作人不是管理员，响应 403；
//   - 其他错误原样返回，由 mhttpx.WriteError 处理（*mvalid.Error 响应 422，其余响应 500）。
func httpError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Employee not found"))
	case errors.Is(err, biz.ErrRoleNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Role not found"))
	case errors.Is(err, biz.ErrLoginNameTaken):
		return mhttpx.NewError(http.StatusConflict, codeLoginNameTaken, mlang.T(ctx, "Login name is already taken"))
	case errors.Is(err, biz.ErrCannotChangeSelf):
		return mhttpx.NewError(http.StatusConflict, codeCannotChangeSelf,
			mlang.T(ctx, "You cannot disable, delete or change the roles of your own account"))
	case errors.Is(err, biz.ErrAdminRequired):
		return mhttpx.NewError(http.StatusForbidden, codeAdminRequired, mlang.T(ctx, "Only administrators can do this"))
	}
	return err
}
