package entry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/service"
)

// Consumer 构造消费组 book.importer 的处理函数。格式和字段错误重试也不会好，
// 返回 mqueue.Permanent 直接进死信；数据库错误原样返回，由队列按配置原地重试。
func Consumer(svc func() *service.BookService) mqueue.Handler {
	return func(ctx context.Context, msg mqueue.TopicMessage) error {
		var in service.ImportInput
		if err := json.Unmarshal(msg.Value, &in); err != nil {
			return mqueue.Permanent(fmt.Errorf("book: decode import: %w", err))
		}
		err := svc().Save(ctx, in)
		if _, ok := errors.AsType[*mvalid.Error](err); ok {
			return mqueue.Permanent(err)
		}
		return err
	}
}
