package entry

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/infra/idb"
	bookentry "github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/book/entry"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/biz"
	"github.com/qq1060656096/drugox/templates/profiles/standard-queue/internal/module/notice/service"
)

// HTTP 是可借提醒的 HTTP 接口，请求体、响应体是 service 的请求和返回类型：
//
//	POST /subscriptions                  订阅 {"reader_id":1,"book_id":1}，响应 201；已经在等时响应 200 和原来的订阅
//	GET  /subscriptions?book_id=1        订阅，可以按图书过滤；status、attempts、last_error 看发送情况
//	GET  /notifications?reader_id=1      已发出的通知，可以按读者过滤
type HTTP struct {
	svc *service.NoticeService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.NoticeService) *HTTP { return &HTTP{svc: svc} }

// Routes 在 r 上注册接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/subscriptions", mhttpx.Handle(h.subscribe))
	r.Get("/subscriptions", mhttpx.Handle(h.subscriptions))
	r.Get("/notifications", mhttpx.Handle(h.notifications))
}

// subscribe 处理 POST /subscriptions。
func (h *HTTP) subscribe(w http.ResponseWriter, r *http.Request) error {
	var req service.CreateSubscriptionRequest
	if err := mhttpx.ReadJSON(r, &req); err != nil {
		return err
	}
	reply, err := h.svc.CreateSubscription(r.Context(), &req)
	if err != nil {
		return httpError(r.Context(), err)
	}
	status := http.StatusOK
	if reply.Created {
		status = http.StatusCreated
	}
	return mhttpx.WriteJSON(w, status, reply)
}

// subscriptions 处理 GET /subscriptions。
func (h *HTTP) subscriptions(w http.ResponseWriter, r *http.Request) error {
	bookID, err := queryID(r, "book_id")
	if err != nil {
		return err
	}
	reply, err := h.svc.ListSubscription(r.Context(), &service.ListSubscriptionRequest{BookID: bookID})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// notifications 处理 GET /notifications。
func (h *HTTP) notifications(w http.ResponseWriter, r *http.Request) error {
	readerID, err := queryID(r, "reader_id")
	if err != nil {
		return err
	}
	reply, err := h.svc.ListNotification(r.Context(), &service.ListNotificationRequest{ReaderID: readerID})
	if err != nil {
		return httpError(r.Context(), err)
	}
	return mhttpx.WriteJSON(w, http.StatusOK, reply)
}

// queryID 读取 ID 查询参数 name，没传时返回 0。
func queryID(r *http.Request, name string) (uint64, error) {
	n, err := bookentry.QueryInt(r, name)
	if err != nil || n < 0 {
		return 0, mhttpx.BadRequest(mlang.T(r.Context(), "Query parameter {{.Name}} must be an integer", map[string]any{"Name": name}))
	}
	return uint64(n), nil
}

// httpError 把 service 返回的错误转成 HTTP 错误。
func httpError(ctx context.Context, err error) error {
	switch {
	case errors.Is(err, biz.ErrReaderNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Reader not found"))
	case errors.Is(err, biz.ErrBookNotFound):
		return mhttpx.NotFound(mlang.T(ctx, "Book not found"))
	case errors.Is(err, idb.ErrUnknownTenant):
		return mhttpx.BadRequest(idb.TenantMessage(ctx, err))
	}
	return err
}
