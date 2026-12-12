package mqueue

import (
	"context"
	"errors"
	"fmt"
	"slices"
)

// ErrInvalidConsumer 表示消费者的定义不合法，或者和配置对不上。
var ErrInvalidConsumer = errors.New("mqueue: invalid consumer")

// Handler 处理一条消息。返回 nil 表示处理成功；返回错误时按配置原地重试、转到重试 topic 或死信；
// 返回 Permanent 包装的错误时跳过所有重试，直接转进死信。
//
// 投递是至少一次，同一条消息可能被处理多次，Handler 必须能重复执行（幂等）。
// ctx 带着 handle_timeout 的截止时间、消息发送时的租户 ID 和日志字段，停止消费时不会被取消，
// 正在处理的消息可以处理完。
type Handler func(ctx context.Context, msg Message) error

// Consumer 是一个消费者，在 app.Module 的 Consumers 里返回。运行参数（超时、重试、死信等）写在配置的
// queue.consumers.<Name> 里。
type Consumer struct {
	// Name 是消费者名：小写字母开头，只包含小写字母、数字、下划线，最长 64 个字符，不能是 default。
	// 在整个应用里唯一，不带模块名，同时是消费组 ID，上线后不要再改，改名相当于换成一个新的消费组。
	Name string
	// Topics 是订阅的 topic，至少一个，都要在配置里声明，并且在同一个连接上。
	Topics []string
	// Handler 处理消息。
	Handler Handler
}

// Validate 检查消费者名合法、至少订阅一个 topic 且不重复、Handler 不为 nil，
// 不合法时返回包装了 ErrInvalidConsumer 的错误。
func (c Consumer) Validate() error {
	if !validConsumerName(c.Name) {
		return fmt.Errorf("%w: name %q, must match [a-z][a-z0-9_]*, be at most %d characters and not be %q",
			ErrInvalidConsumer, c.Name, maxConsumerName, DefaultConsumer)
	}
	if len(c.Topics) == 0 {
		return fmt.Errorf("%w: consumer %s has no topics", ErrInvalidConsumer, c.Name)
	}
	for i, t := range c.Topics {
		if slices.Contains(c.Topics[:i], t) {
			return fmt.Errorf("%w: consumer %s subscribes to topic %s twice", ErrInvalidConsumer, c.Name, t)
		}
	}
	if c.Handler == nil {
		return fmt.Errorf("%w: consumer %s has no Handler", ErrInvalidConsumer, c.Name)
	}
	return nil
}

// permanentError 是 Permanent 包装的错误。
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// Permanent 包装 err，表示这条消息重试也不会成功（如内容格式不对），Handler 返回它时跳过所有重试，直接转进死信。
// err 为 nil 时返回 nil。
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent 报告 err 是否由 Permanent 包装。
func IsPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}
