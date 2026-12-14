package mqueue

import (
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
)

var (
	// ErrUnknownDriver 表示连接使用的驱动没有注册。
	ErrUnknownDriver = errors.New("mqueue: unknown driver")
	// ErrConnectionNotFound 表示配置里没有这个连接。
	ErrConnectionNotFound = errors.New("mqueue: connection not found")
	// ErrProducerNotFound 表示连接的配置里没有这个生产者。
	ErrProducerNotFound = errors.New("mqueue: producer not found")
	// ErrGroupNotFound 表示连接的配置里没有这个消费组。
	ErrGroupNotFound = errors.New("mqueue: consumer group not found")
	// ErrInvalidConsumer 表示注册的消费者不合法（没有处理函数、同一个消费组注册了两次），或者配置里的消费组没有注册消费者。
	ErrInvalidConsumer = errors.New("mqueue: invalid consumer")
	// ErrTopicNotAllowed 表示 topic 没有在这个连接上声明，或者是某个消费组的死信 topic，业务不可以往它发送。
	ErrTopicNotAllowed = errors.New("mqueue: topic not allowed")
	// ErrTopicNotFound 表示 topic 在后端里不存在。mqueue 不自动建 topic：用 queue topic create 建，或者由运维建。
	ErrTopicNotFound = errors.New("mqueue: topic not found in the backend")
	// ErrMessageTooLarge 表示有一条消息超过了 MaxMessageBytes。
	ErrMessageTooLarge = errors.New("mqueue: message too large")
	// ErrReservedHeader 表示消息用了 mqueue 自己的 header：以 HeaderPrefix 开头，或者是 HeaderTenant。
	ErrReservedHeader = errors.New("mqueue: reserved header")
)

// Option 是 New 的可选参数。
type Option func(*options)

// options 是 New 的可选参数的集合。
type options struct {
	logger *slog.Logger
}

// WithLogger 设置记日志用的 logger，默认用 slog.Default()。
func WithLogger(l *slog.Logger) Option {
	return func(o *options) {
		if l != nil {
			o.logger = l
		}
	}
}

// Manager 管理 queue 段的所有连接，可以并发使用。
type Manager struct {
	logger *slog.Logger
	conns  map[string]*Connection // 连接名 → 连接，New 之后不再变化
	order  []*Connection          // 按配置的顺序，Close 按相反顺序关闭

	closeOnce sync.Once
	closeErr  error
}

// New 校验配置，按配置的顺序用各自的驱动创建连接。不连后端：要用后端的操作在调用时才连。
// 某个连接创建失败时，会关闭已创建的连接再返回错误。
//
// 之后在连接上取生产者（Connection.Producer）、注册消费者（Connection.Consumer），
// 注册完用 CheckConsumers 对照配置，再用 Run 运行消费者。
func New(cfg Config, env Env, opts ...Option) (*Manager, error) {
	o := options{logger: slog.Default()}
	for _, opt := range opts {
		opt(&o)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{logger: o.logger, conns: make(map[string]*Connection, len(cfg))}
	for _, cc := range cfg {
		c, err := newConnection(cc, env, o.logger)
		if err != nil {
			return nil, errors.Join(fmt.Errorf("mqueue: open connection %s: %w", cc.Name, err), m.closeAll())
		}
		m.conns[cc.Name] = c
		m.order = append(m.order, c)
	}
	return m, nil
}

// Connection 返回名为 name 的连接，同一个名字每次返回同一个实例；配置里没有时返回 ErrConnectionNotFound。
func (m *Manager) Connection(name string) (*Connection, error) {
	c, ok := m.conns[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not in the queue section", ErrConnectionNotFound, name)
	}
	return c, nil
}

// MustConnection 同 Connection，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustConnection(name string) *Connection {
	c, err := m.Connection(name)
	if err != nil {
		panic(err)
	}
	return c
}

// Connections 返回所有连接，按配置的顺序。
func (m *Manager) Connections() []*Connection {
	return slices.Clone(m.order)
}

// Consumers 返回所有连接上已经注册的消费者，按配置的顺序。
func (m *Manager) Consumers() []*Consumer {
	var out []*Consumer
	for _, c := range m.order {
		out = append(out, c.Consumers()...)
	}
	return out
}

// CheckConsumers 对照配置里的消费组和注册的消费者：每个消费组都要注册一个消费者，否则返回包装 ErrInvalidConsumer 的错误，
// 所有没注册的一次报全。配置里没有的 group_id 在注册的那一句就失败了（Connection.Consumer），所以两边一一对应。
// 启动时在所有消费者都注册完之后调用。
func (m *Manager) CheckConsumers() error {
	var errs []error
	for _, c := range m.order {
		for _, g := range c.groups {
			if !c.registered(g.id) {
				errs = append(errs, fmt.Errorf("%w: queue[%s].consumers[%s] is configured, but no consumer is registered for it: "+
					"register one with Connection.MustConsumer or remove it from the config", ErrInvalidConsumer, c.name, g.id))
			}
		}
	}
	return errors.Join(errs...)
}

// Close 关闭所有连接，多次调用安全，之后的调用返回第一次的结果。关闭前要先停止 Run。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.closeErr = m.closeAll()
	})
	return m.closeErr
}

// closeAll 按创建的相反顺序关闭已创建的连接，汇总所有错误。
func (m *Manager) closeAll() error {
	var errs []error
	for _, c := range slices.Backward(m.order) {
		if err := c.conn.Close(); err != nil {
			errs = append(errs, fmt.Errorf("mqueue: close connection %s: %w", c.name, err))
		}
	}
	return errors.Join(errs...)
}
