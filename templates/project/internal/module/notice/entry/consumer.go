package entry

import (
	"context"
	"errors"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/notice/service"
)

// Consumer 返回消费组 notice.notifier 的处理函数。svc 在处理消息时调用，那时应用已经 Boot。
func Consumer(svc func() *service.NoticeService) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		s := svc()
		if s == nil {
			return errors.New("notice: module is not booted")
		}
		return s.HandleBookAvailable(ctx, msg)
	}
}
