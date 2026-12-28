package mqueue

import (
	"context"
	"errors"
)

// Handler 处理一条消息。返回 nil 表示处理成功；返回错误时原地重试，一共处理 attempts 次，之后按 on_exhausted
// 进死信或丢弃；返回 Permanent 包装的错误时不再重试，马上按 on_exhausted 处理。panic 当作失败。
//
// 投递是至少一次，同一条消息可能被处理多次，Handler 必须能重复执行。
// ctx 带着 handle_timeout 的截止时间、消息发送时的租户 ID 和日志字段（group_id、topic、partition、offset、attempt），
// 停止消费时不会被取消，正在处理的消息可以处理完。Handler 必须守这个截止时间：mqueue 一直等它返回，不强行中断。
type Handler func(ctx context.Context, msg TopicMessage) error

// Consumer 是在连接上按一个消费组的配置和处理函数建出的消费者，用 Connection.Consumer 注册。
// Manager.Run 把它运行起来之后是这个消费组里的一个成员，起几个进程就有几个。
type Consumer struct {
	conn    *Connection
	g       *group
	handler Handler
}

// GroupID 返回消费组 ID。
func (c *Consumer) GroupID() string { return c.g.id }

// Connection 返回消费者所在的连接。
func (c *Consumer) Connection() *Connection { return c.conn }

// Info 返回消费组的配置。
func (c *Consumer) Info() GroupInfo { return c.conn.groupInfo(c.g) }

// permanentError 是 Permanent 包装的错误。
type permanentError struct{ err error }

// Error 返回被包装错误的消息。
func (e *permanentError) Error() string { return e.err.Error() }

// Unwrap 返回标为不可重试的原始错误。
func (e *permanentError) Unwrap() error { return e.err }

// Permanent 包装 err，表示这条消息再试也没用（如内容格式不对）：Handler 返回它时不再原地重试，
// 马上按 on_exhausted 进死信或丢弃。err 为 nil 时返回 nil。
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
