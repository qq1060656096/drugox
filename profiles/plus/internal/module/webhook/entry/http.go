package entry

import (
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/service"
)

// MaxBody 是请求体的上限：Kafka 默认只接受 1 MiB 左右的消息（broker 的 message.max.bytes），留出余量。
const MaxBody = 512 << 10

// HTTP 是 webhook 的 HTTP 接口，在模块的 Routes 里创建并注册路由：
//
//	POST /webhooks/{source}   请求体原样写进队列，响应 202 和写到的分区、位置
//
// 收到时只做最少的事、尽快返回，内容在消费组的处理函数里检查和处理。写进队列返回 nil 时消息已经由 Kafka 的
// 所有同步副本确认（生产者配的是 acks: all）；返回错误时响应 500，消息可能已经写入，调用方重发会产生重复，所以处理要能重复执行。
type HTTP struct {
	svc *service.WebhookService
}

// NewHTTP 创建调用 svc 的 HTTP 接口。
func NewHTTP(svc *service.WebhookService) *HTTP {
	return &HTTP{svc: svc}
}

// Routes 在 r 上注册 webhook 的接口。
func (h *HTTP) Routes(r chi.Router) {
	r.Post("/webhooks/{source}", mhttpx.Handle(h.receive))
}

// receive 处理 POST /webhooks/{source}：请求体为空或超过 MaxBody 时响应 400，来源不合法时响应 422。
func (h *HTTP) receive(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxBody))
	if maxErr, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return mhttpx.BadRequest(mlang.T(ctx, "Webhook body must not exceed {{.Limit}} bytes", map[string]any{"Limit": maxErr.Limit}))
	}
	if err != nil {
		return err
	}
	if len(body) == 0 {
		return mhttpx.BadRequest(mlang.T(ctx, "Webhook body is empty"))
	}
	out, err := h.svc.Receive(ctx, service.ReceiveInput{Source: chi.URLParam(r, "source"), Body: body})
	if err != nil {
		return err // 校验失败响应 422，其他错误响应 500
	}
	return mhttpx.WriteJSON(w, http.StatusAccepted, out)
}
