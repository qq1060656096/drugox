package webhook

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/qq1060656096/drugox/mqueue"
)

// errNotJSON 表示请求体不是 JSON。
var errNotJSON = errors.New("webhook: body is not valid json")

// process 返回消费者 webhook_process 的处理函数：检查请求体是 JSON，记一条日志。
//
// 不是 JSON 时返回 mqueue.Permanent：内容不会变，重试也没用，直接进死信 webhook_process_dlq，
// 可以用 queue dead-letter show 查看，改好处理逻辑后用 queue dead-letter replay 重新处理。
// 返回其他错误时按配置原地重试、转到重试 topic 再处理，最后还失败才进死信。
//
// 投递是至少一次：进程在提交位置前退出时，重启后同一条消息会再处理一次。真实的处理要能重复执行，
// 比如按 webhook 里的事件 ID 判断是否处理过。
func process(logger *slog.Logger) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.Message) error {
		if !json.Valid(msg.Value) {
			return mqueue.Permanent(errNotJSON)
		}
		// ctx 里带着 consumer、topic、partition、position、attempt，用带 ctx 的方法记日志时自动带上
		logger.InfoContext(ctx, "webhook processed", slog.String("source", msg.Key), slog.Int("bytes", len(msg.Value)))
		return nil
	}
}
