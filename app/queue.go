package app

import (
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"
)

// newQueue 在配了 queue 段（cfg 不为 nil）时创建 a.Queue，队列的日志写进 queue 通道；然后按注册顺序调用各模块的
// Consumers 注册消费者，最后对照配置：配置里的每个消费组都要有模块注册，否则返回错误。
// 没配 queue 段但有模块要注册消费者时返回错误。
func (a *App) newQueue(cfg *mqueue.Config) error {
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
		if err := registerConsumers(m, a); err != nil {
			errs = append(errs, err)
		}
	}
	if len(errs) > 0 {
		// 注册到一半失败的模块，后面的消费者都没注册上；这时再对照配置只会多出一批“没注册”的错误
		return errors.Join(errs...)
	}
	return q.CheckConsumers()
}

// registerConsumers 调用模块 m 的 Consumers。模块用 MustConnection、MustConsumer 注册，名字和配置对不上时它们 panic：
// 这里把这类 panic 转成带模块名的错误，让启动失败时给出一条清楚的错误信息；别的 panic 照旧抛出。
func registerConsumers(m Module, a *App) (err error) {
	defer func() {
		v := recover()
		if v == nil {
			return
		}
		e, ok := v.(error)
		if !ok || !isQueueSetupError(e) {
			panic(v)
		}
		err = fmt.Errorf("app: module %s: %w", m.Name, e)
	}()
	m.Consumers(a)
	return nil
}

// isQueueSetupError 报告 err 是不是取连接、取生产者、注册消费者时名字和配置对不上的错误。
func isQueueSetupError(err error) bool {
	for _, target := range []error{
		mqueue.ErrConnectionNotFound, mqueue.ErrProducerNotFound, mqueue.ErrGroupNotFound, mqueue.ErrInvalidConsumer,
	} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}
