package entry

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"

	"github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/bookimport/service"
)

// HTTP 是导入的 HTTP 接口：
//
//	POST /books/import   请求体是图书数组 [{"isbn":"...","title":"...","copies":1}]，响应 202 {"accepted":n}
type HTTP struct {
	svc *service.BookImportService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.BookImportService) *HTTP { return &HTTP{svc: svc} }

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
	reply, err := h.svc.ImportBooks(r.Context(), &service.ImportBooksRequest{Books: items})
	if err != nil {
		return err
	}
	return mhttpx.WriteJSON(w, http.StatusAccepted, reply)
}
