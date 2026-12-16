//drugox:file queue

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"
)

// Option 是 NewProductService 的选项。
type Option func(*ProductService)

// WithEvents 让 CreateProduct 在保存记录后用生产者 p 把新建事件发到 topic，见 publishCreated。
// 不用这个选项时不发事件：只测接口的测试就是这样。
func WithEvents(p Producer, topic string) Option {
	return func(s *ProductService) { s.producer, s.topic = p, topic }
}

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// ProductCreatedEvent 是新建事件：新建记录后以 JSON 发到队列，本模块的消费组处理它。
// 它是队列里消息的格式，和接口返回的 Product 分开定义：改接口的返回时，不会悄悄改掉队列里的消息格式。
// json 标签名也是校验错误里的字段名。
type ProductCreatedEvent struct {
	// ID 是新记录的 ID，也是消息的 key。
	ID uint64 `json:"id" validate:"required"`
	// Name 是新记录的名称。
	Name string `json:"name" validate:"required"`
	// Status 是新记录的状态。
	Status string `json:"status"`
}

// publishCreated 把新建的记录 p 作为新建事件同步发到队列：key 是记录 ID，同一条记录的事件在同一个分区里
// 按顺序处理；value 是 ProductCreatedEvent 的 JSON。没有生产者时什么都不做。返回时事件已经持久化在队列里。
//
// 事件在记录保存之后才发：发送失败时记录已经保存，调用方却收到错误。要保证写库和发事件都不丢，
// 改成在同一个事务里把事件写进本地的发件箱表，再由任务转发到队列，见图书示例 plus 里的 notice 模块（drugox new --example plus）。
func (s *ProductService) publishCreated(ctx context.Context, p Product) error {
	if s.producer == nil {
		return nil
	}
	value, err := json.Marshal(ProductCreatedEvent{ID: p.ID, Name: p.Name, Status: p.Status})
	if err != nil {
		return err
	}
	msg := mqueue.Message{Key: strconv.FormatUint(p.ID, 10), Value: value}
	if _, err := s.producer.Send(ctx, s.topic, msg); err != nil {
		return fmt.Errorf("product: send created event %d: %w", p.ID, err)
	}
	return nil
}

// HandleProductCreated 处理一条新建事件，事件不合法时返回 *mvalid.Error。消费者（entry.Consumer）把消息解码后调用它。
//
// 收到事件后要做的事写在这里，如发通知、同步到别的系统。返回的错误由 entry 决定重试还是进死信：
// 校验失败这类再试也不会成功的直接进死信，其他错误按消费组配置的 attempts、backoff 重试。
// 同一条消息可能处理不止一次（如处理完还没提交位置时进程退出），重复处理要得到同样的结果。
func (s *ProductService) HandleProductCreated(ctx context.Context, ev *ProductCreatedEvent) error {
	return mvalid.Validate(ctx, ev)
}
