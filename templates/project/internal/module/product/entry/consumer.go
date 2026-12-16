//drugox:file queue

package entry

import (
	"context"
	"errors"
	"log/slog"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// Consumer 返回处理新建事件的消费组的处理函数：交给 service 处理，成功后用 log 写一行日志。
// svc 在处理消息时调用，那时应用已经 Boot。返回的错误决定重试还是进死信，见 service.ProductService.HandleProductCreated。
func Consumer(log *slog.Logger, svc func() *service.ProductService) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		s := svc()
		if s == nil {
			return errors.New("product: module is not booted")
		}
		p, err := s.HandleProductCreated(ctx, msg)
		if err != nil {
			return err
		}
		log.InfoContext(ctx, "product created", "id", p.ID, "name", p.Name)
		return nil
	}
}
