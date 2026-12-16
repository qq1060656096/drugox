package entry

import (
	"context"
	"errors"
	"log/slog"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/service"
)

// Consumer 返回处理新建事件的消费组的处理函数：交给 service 处理，成功后用 log 写一行日志。
// svc 在处理消息时调用，那时应用已经 Boot。返回的错误决定重试还是进死信，见 service.TicketService.HandleCreated。
func Consumer(log *slog.Logger, svc func() *service.TicketService) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		s := svc()
		if s == nil {
			return errors.New("ticket: module is not booted")
		}
		out, err := s.HandleCreated(ctx, msg)
		if err != nil {
			return err
		}
		log.InfoContext(ctx, "ticket created", "id", out.ID, "name", out.Name)
		return nil
	}
}
