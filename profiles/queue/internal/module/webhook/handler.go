package webhook

import (
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/qq1060656096/drugox/mhttpx"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"
)

// maxBody 是请求体的上限：一条消息的 key、内容、header 加起来不能超过 mqueue.MaxMessageBytes。
const maxBody = 512 << 10

// publisher 是发送消息用到的方法，*mqueue.Topic 实现了它，测试里换成假的。
type publisher interface {
	Publish(ctx context.Context, msgs ...mqueue.Message) ([]mqueue.PublishResult, error)
}

// receiveParams 是 POST /webhooks/{source} 的路径参数。
type receiveParams struct {
	// Source 是 webhook 的来源，如 github，用作消息的 key。
	Source string `json:"source" validate:"max=64"`
}

// receiveResponse 是 POST /webhooks/{source} 的响应体：消息写到的分区和位置，排查问题时用。
type receiveResponse struct {
	// Partition 是消息写到的分区。
	Partition int `json:"partition"`
	// Position 是消息在分区里的位置，和 queue dead-letter show 等命令里的位置一样。
	Position string `json:"position"`
}

// handleReceive 返回 POST /webhooks/{source} 的处理器：不解析请求体，原样作为消息发送到 webhook_received，返回 202。
// 收到时只做最少的事、尽快返回，内容在消费者里检查和处理。Publish 返回 nil 时消息已经写进库里，进程退出也不会丢；
// 返回错误时响应 500，消息可能已经写入，调用方重发会产生重复，所以处理要能重复执行。
func handleReceive(topic publisher) mhttpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		ctx := r.Context()
		p := receiveParams{Source: chi.URLParam(r, "source")}
		if err := mvalid.Validate(ctx, p); err != nil {
			return err // 校验失败响应 422 和字段错误列表
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBody))
		if maxErr, ok := errors.AsType[*http.MaxBytesError](err); ok {
			return mhttpx.BadRequest(mlang.T(ctx, "Webhook body must not exceed {{.Limit}} bytes", map[string]any{"Limit": maxErr.Limit}))
		}
		if err != nil {
			return err
		}
		if len(body) == 0 {
			return mhttpx.BadRequest(mlang.T(ctx, "Webhook body is empty"))
		}
		rs, err := topic.Publish(ctx, mqueue.Message{Key: p.Source, Value: body})
		if err != nil {
			return err
		}
		return mhttpx.WriteJSON(w, http.StatusAccepted, receiveResponse{Partition: rs[0].Partition, Position: rs[0].Position})
	}
}
