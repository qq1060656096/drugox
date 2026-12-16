// Package entry 是借阅的入口层：HTTP 接口（http.go）和命令行（cmd.go）。
// 借书、还书只有 HTTP 接口：它们要删除服务进程里的图书缓存（内存缓存只在服务进程里）。
package entry

import (
	"context"
	"errors"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	bookentry "github.com/qq1060656096/drugox/templates/project/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/lending/service"
)

// HTTP 是借阅的 HTTP 接口，请求体、响应体是 service 的请求和返回类型：
//
//	POST /readers                  登记读者 {"name":"..."}，响应 201
//	GET  /readers/{id}             取一位读者，active_loans 是借阅未还的数量
//	GET  /readers/{id}/loans       读者的借阅记录，?active=true 只看没还的
//	POST /loans                    借书 {"reader_id":1,"book_id":1}，响应 201；没有可借的、到了上限响应 409
//	POST /loans/{id}/return        还书；已经还过响应 409
//	GET  /lending/policy           本馆的借阅规则
//	PUT  /lending/policy           修改借阅规则 {"max_loans":5,"loan_days":30}
type HTTP struct {
	svc *service.LendingService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.LendingService) *HTTP { return &HTTP{svc: svc} }

// Routes 在 r 上注册接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/readers", mhttpx.Handle(h.createReader))
	r.Get("/readers/{id}", mhttpx.Handle(h.getReader))
	r.Get("/readers/{id}/loans", mhttpx.Handle(h.loans))
	r.Post("/loans", mhttpx.Handle(h.borrow))
	r.Post("/loans/{id}/return", mhttpx.Handle(h.giveBack))
	r.Get("/lending/policy", mhttpx.Handle(h.policy))
	r.Put("/lending/policy", mhttpx.Handle(h.setPolicy))
}

// createReader 处理 POST /readers。
func (h *HTTP) createReader(w http.ResponseWriter, r *http.Request) error {
	var req service.CreateReaderRequest
	if err := mhttpx.ReadJSON(r, &req); err != nil {
		return err
	}
	reply, err := h.svc.CreateReader(r.Context(), &req)
	if err != nil {
		return httpError(r.Context(), err)
	}
	w.Header().Set("Location", "/readers/"+strconv.FormatUint(reply.ID, 10))
	return mhttpx.WriteJSON(w, http.StatusCreated, reply)
}

// getReader 处理 GET /readers/{id}。
func (h *HTTP) getReader(w http.ResponseWriter, r *http.Request) error {
	id, err := bookentry.PathID(r)
	if err != nil {
		return err
	}
	reply, err := h.svc.GetReader(r.Context(), &service.GetReaderRequest{ID: id})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// loans 处理 GET /readers/{id}/loans。
func (h *HTTP) loans(w http.ResponseWriter, r *http.Request) error {
	id, err := bookentry.PathID(r)
	if err != nil {
		return err
	}
	reply, err := h.svc.ListLoan(r.Context(), &service.ListLoanRequest{ReaderID: id, ActiveOnly: r.URL.Query().Get("active") == "true"})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// borrow 处理 POST /loans。
func (h *HTTP) borrow(w http.ResponseWriter, r *http.Request) error {
	var req service.BorrowBookRequest
	if err := mhttpx.ReadJSON(r, &req); err != nil {
		return err
	}
	reply, err := h.svc.BorrowBook(r.Context(), &req)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusCreated, reply)
}

// giveBack 处理 POST /loans/{id}/return。
func (h *HTTP) giveBack(w http.ResponseWriter, r *http.Request) error {
	id, err := bookentry.PathID(r)
	if err != nil {
		return err
	}
	reply, err := h.svc.ReturnBook(r.Context(), &service.ReturnBookRequest{LoanID: id})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// policy 处理 GET /lending/policy。
func (h *HTTP) policy(w http.ResponseWriter, r *http.Request) error {
	reply, err := h.svc.GetPolicy(r.Context(), &service.GetPolicyRequest{})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// setPolicy 处理 PUT /lending/policy。
func (h *HTTP) setPolicy(w http.ResponseWriter, r *http.Request) error {
	var req service.UpdatePolicyRequest
	if err := mhttpx.ReadJSON(r, &req); err != nil {
		return err
	}
	reply, err := h.svc.UpdatePolicy(r.Context(), &req)
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// httpError 把 service 返回的错误转成 HTTP 错误。
func httpError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrReaderNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Reader not found"))
	case errors.Is(err, biz.ErrBookNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found"))
	case errors.Is(err, biz.ErrLoanNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Loan not found"))
	case errors.Is(err, biz.ErrNoCopies):
		return mhttpx.Conflict(mlang.T(ctx, "No copies of the book are available"))
	case errors.Is(err, biz.ErrLimitReached):
		return mhttpx.Conflict(mlang.T(ctx, "The reader has reached the loan limit"))
	case errors.Is(err, biz.ErrAlreadyReturned):
		return mhttpx.Conflict(mlang.T(ctx, "The loan has already been returned"))
	case errors.Is(err, bizdb.ErrUnknownTenant):
		return mhttpx.BadRequest(mlang.T(ctx, "Unknown tenant"))
	case errors.Is(err, biz.ErrDrill):
		return &mhttpx.Error{Status: http.StatusInternalServerError, Code: "drill",
			Detail: mlang.T(ctx, "Return failed on purpose (lending.fail_return); nothing was changed"), Err: err}
	}
	return err
}
