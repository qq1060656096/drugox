package app

import (
	"errors"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"
)

// newQueue 收集各模块的消费者，配了 queue 段（cfg 不为 nil）时创建 a.Queue，队列的日志写进 queue 通道。
// 没配 queue 段但有模块返回了消费者时返回错误。
func (a *App) newQueue(cfg *mqueue.Config) error {
	consumers, owners, err := moduleConsumers(a.Modules, a)
	if err != nil {
		return err
	}
	if cfg == nil {
		if len(consumers) > 0 {
			return fmt.Errorf("app: module %s has consumers, but the queue section is not configured", owners[0])
		}
		return nil
	}
	var env mqueue.Env
	if a.DB != nil {
		env.DB = a.DB.Conn
	}
	a.Queue, err = mqueue.New(*cfg, env, consumers, mqueue.WithLogger(a.Log.Channel("queue")))
	return err
}

// moduleConsumers 按注册顺序收集各模块的消费者，owners[i] 是 consumers[i] 所属的模块名。
// 两个模块用了同一个消费者名时返回错误；同一个模块里重名由 mqueue.New 检查。
func moduleConsumers(modules []Module, a *App) (consumers []mqueue.Consumer, owners []string, err error) {
	seen := make(map[string]string) // 消费者名 → 模块名
	var errs []error
	for _, m := range modules {
		if m.Consumers == nil {
			continue
		}
		for _, c := range m.Consumers(a) {
			if owner, ok := seen[c.Name]; ok && owner != m.Name {
				errs = append(errs, fmt.Errorf("app: %w: consumer %q of module %s is already defined by module %s",
					mqueue.ErrInvalidConsumer, c.Name, m.Name, owner))
				continue
			}
			seen[c.Name] = m.Name
			consumers = append(consumers, c)
			owners = append(owners, m.Name)
		}
	}
	if len(errs) > 0 {
		return nil, nil, errors.Join(errs...)
	}
	return consumers, owners, nil
}
