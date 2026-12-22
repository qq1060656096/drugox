package entry

import (
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"

	"github.com/qq1060656096/drugox/templates/project/internal/module/legacy/service"
)

// 老系统的返回码。
const (
	codeOK            = 0    // 成功
	codeInvalid       = 1001 // 请求缺少字段
	codeUnknownReader = 1002 // 读者没有登记
)

// reply 是老系统的响应格式，code 是 0 才算成功。
type reply struct {
	Code int    `json:"code"`
	Msg  string `json:"msg,omitempty"`
}

// HTTP 是模拟的老系统的 HTTP 接口：
//
//	POST /legacy/points             还书加分 {"loan_id":"L-1001","reader":"R-1"}，响应 {"code":0}；同一次借阅只加一次
//	GET  /legacy/readers            读者和积分
//	PUT  /legacy/readers/{reader}   登记读者
type HTTP struct {
	svc *service.PointService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.PointService) *HTTP { return &HTTP{svc: svc} }

// Routes 在 r 上注册接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/legacy/points", mhttpx.Handle(h.addPoints))
	r.Get("/legacy/readers", mhttpx.Handle(h.listReader))
	r.Put("/legacy/readers/{reader}", mhttpx.Handle(h.registerReader))
}

// addPoints 处理 POST /legacy/points：缺字段、读者没有登记时响应 422 和对应的返回码。
func (h *HTTP) addPoints(w http.ResponseWriter, r *http.Request) error {
	var req service.AddPointsRequest
	if err := mhttpx.ReadJSON(r, &req); err != nil {
		return err
	}
	err := h.svc.AddPoints(r.Context(), &req)
	switch {
	case errors.Is(err, service.ErrInvalid):
		return mhttpx.WriteJSON(w, http.StatusUnprocessableEntity, reply{Code: codeInvalid, Msg: err.Error()})
	case errors.Is(err, service.ErrReaderNotFound):
		return mhttpx.WriteJSON(w, http.StatusUnprocessableEntity, reply{Code: codeUnknownReader, Msg: err.Error()})
	case err != nil:
		return err
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply{Code: codeOK})
}

// listReader 处理 GET /legacy/readers。
func (h *HTTP) listReader(w http.ResponseWriter, r *http.Request) error {
	return mhttpx.WriteJSON(w, http.StatusOK, h.svc.ListReader(r.Context()))
}

// registerReader 处理 PUT /legacy/readers/{reader}，已登记的不变。
func (h *HTTP) registerReader(w http.ResponseWriter, r *http.Request) error {
	h.svc.RegisterReader(r.Context(), chi.URLParam(r, "reader"))
	return mhttpx.WriteJSON(w, http.StatusOK, reply{Code: codeOK})
}
