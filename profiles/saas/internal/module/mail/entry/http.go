package entry

import (
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/mail/service"
)

// HTTP 是邮件的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	POST /mails   请求体是 service.SendInput，邮件写进队列，响应 202 和写到的分区、位置
//
// 这是演示用的接口，没有鉴权，任何人都能让应用发邮件。实际项目里由业务代码调用 MailService.Send
// （如注册成功后发欢迎邮件），对外开放时先加上鉴权，或者删掉这个文件和模块里的 Routes。
type HTTP struct {
	svc *service.MailService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.MailService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册邮件的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/mails", mhttpx.Handle(h.send))
}

// send 处理 POST /mails：请求体有问题响应 400，校验失败响应 422。
func (h *HTTP) send(w http.ResponseWriter, r *http.Request) error {
	var in service.SendInput
	if err := mhttpx.ReadJSON(r, &in); err != nil {
		return err
	}
	out, err := h.svc.Send(r.Context(), in)
	if err != nil {
		return err // *mvalid.Error 响应 422，其他错误响应 500
	}
	return mhttpx.WriteJSON(w, http.StatusAccepted, out)
}
