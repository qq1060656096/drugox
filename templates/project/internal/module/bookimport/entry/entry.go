// Package entry 是导入的入口：HTTP 提交和消费者。
package entry

import (
	"context"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/bookimport/service"
)

// HTTP 是导入的 HTTP 接口：
//
//	POST /books/import   请求体是图书数组 [{"isbn":"...","title":"...","copies":1}]，响应 202 {"accepted":n}
type HTTP struct {
	svc *service.Importer
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.Importer) *HTTP { return &HTTP{svc: svc} }

// Routes 在 r 上注册接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/books/import", mhttpx.Handle(h.submit))
}

// submit 处理 POST /books/import：发送成功就响应 202，消费者处理之前图书还没入库。
func (h *HTTP) submit(w http.ResponseWriter, r *http.Request) error {
	var items []service.Item
	if err := mhttpx.ReadJSON(r, &items); err != nil {
		return err
	}
	out, err := h.svc.Submit(r.Context(), items)
	if err != nil {
		return err
	}
	return mhttpx.WriteJSON(w, http.StatusAccepted, out)
}

// Consumer 返回消费组 book.importer 的处理函数。svc 在处理消息时调用，那时应用已经 Boot。
func Consumer(svc func() *service.Importer) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		s := svc()
		if s == nil {
			return errors.New("bookimport: module is not booted")
		}
		return s.Handle(ctx, msg)
	}
}
