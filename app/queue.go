package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"
)

// newQueue 在配了 queue 段（cfg 不为 nil）时创建 a.Queue，队列的日志写进 queue 通道；然后按注册顺序调用各模块的
// Consumers，把返回的消费者注册到各自的连接上，最后对照配置：配置里的每个消费组都要有模块注册，needHandlers 为 false 时不对照。
// 名字和配置对不上、重复注册、没注册的错误一次全部返回。没配 queue 段但有模块要注册消费者时返回错误。
func (a *App) newQueue(cfg *mqueue.Config, needHandlers bool) error {
	if cfg == nil {
		for _, m := range a.Modules {
			if m.Consumers != nil {
				return fmt.Errorf("app: module %s registers consumers, but the queue section is not configured", m.Name)
			}
		}
		return nil
	}
	var env mqueue.Env
	if a.DB != nil {
		env.DB = a.DB.Conn
	}
	q, err := mqueue.New(*cfg, env, mqueue.WithLogger(a.Log.Channel("queue")))
	if err != nil {
		return err
	}
	a.Queue = q
	var errs []error
	for _, m := range a.Modules {
		if m.Consumers == nil {
			continue
		}
		for _, c := range m.Consumers(a) {
			if handler := c.Handler; handler != nil {
				c.Handler = func(ctx context.Context, msg mqueue.TopicMessage) error { return handler(a.withDefault(ctx), msg) }
			}
			if err := registerConsumer(q, c); err != nil {
				errs = append(errs, fmt.Errorf("app: module %s: %w", m.Name, err))
			}
		}
	}
	if needHandlers {
		errs = append(errs, q.CheckConsumers())
	}
	return errors.Join(errs...)
}

// registerConsumer 把 c 注册到它的连接上。
func registerConsumer(q *mqueue.Manager, c Consumer) error {
	conn, err := q.Connection(c.Connection)
	if err != nil {
		return err
	}
	_, err = conn.Consumer(c.GroupID, c.Handler)
	return err
}
