package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
)

var (
	// ErrUnknownDriver 表示连接使用的驱动没有注册。
	ErrUnknownDriver = errors.New("mqueue: unknown driver")
	// ErrTopicNotFound 表示没有声明这个 topic。
	ErrTopicNotFound = errors.New("mqueue: topic not found")
	// ErrReservedTopic 表示这个 topic 是某个消费者的重试 topic 或死信 topic，业务代码不能发送到它，消费者也不能订阅它。
	ErrReservedTopic = errors.New("mqueue: topic is a retry or dead letter topic")
	// ErrConsumerNotFound 表示没有注册这个消费者。
	ErrConsumerNotFound = errors.New("mqueue: consumer not found")
	// ErrConnNotFound 表示没有这个连接，或者它没有被任何 topic 用到（这样的连接不会创建）。
	ErrConnNotFound = errors.New("mqueue: connection not found")
	// ErrTopicMismatch 表示 topic 在后端里不存在，或者分区数和配置不一致。
	ErrTopicMismatch = errors.New("mqueue: topic does not match the config")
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

// TopicRole 是 topic 的用途。
type TopicRole string

const (
	// RoleTopic 是业务 topic：业务代码发送，消费者订阅。
	RoleTopic TopicRole = "topic"
	// RoleRetry 是某个消费者的重试 topic。
	RoleRetry TopicRole = "retry"
	// RoleDeadLetter 是某个消费者的死信 topic。
	RoleDeadLetter TopicRole = "dead_letter"
)

// TopicInfo 是一个 topic 的配置和它在后端里的实际情况，queue topic list 命令用它列出要建的 topic。
type TopicInfo struct {
	TopicSpec
	// Connection 是连接名。
	Connection string
	// Role 是 topic 的用途。
	Role TopicRole
	// Consumer 是重试 topic、死信 topic 所属的消费者名，业务 topic 为空。
	Consumer string
	// Status 是 topic 在后端里的实际情况。
	Status TopicStatus
}

// ConsumerInfo 是一个消费者用到的连接和 topic，queue consumer list 命令用它列出消费者。
type ConsumerInfo struct {
	// Name 是消费者名，也是它的消费组名。
	Name string
	// Connection 是订阅的 topic、重试 topic、死信 topic 所在的连接名。
	Connection string
	// Topics 是订阅的 topic，按 Consumer.Topics 的顺序。
	Topics []string
	// Retry 是各档重试，按配置的顺序；没有重试时为空。
	Retry []RetryConfig
	// DeadLetterTopic 是死信 topic，为空表示不要死信。
	DeadLetterTopic string
}

// Manager 管理队列的连接、topic 和消费者，可以并发使用。
type Manager struct {
	cfg    Config
	env    Env
	logger *slog.Logger

	conns     map[string]Conn   // 连接名 → Conn，只包含被 topic 用到的连接
	connNames []string          // 排好序的连接名，Close 按相反顺序关闭
	topics    map[string]*Topic // topic 名 → Topic
	reserved  map[string]string // 重试 topic、死信 topic → 所属的消费者名
	roles     map[string]TopicRole

	consumers     map[string]*consumerEntry // 消费者名 → 消费者
	consumerNames []string                  // 排好序的消费者名

	closeOnce sync.Once
	closeErr  error
}

// consumerEntry 是一个注册了的消费者和它实际生效的配置。
type consumerEntry struct {
	c    Consumer
	s    consumerSettings
	conn string // 订阅的 topic、重试 topic、死信 topic 所在的连接
}

// topics 返回消费者要读写的所有 topic：订阅的 topic、重试 topic、死信 topic。
func (e *consumerEntry) topics() []string {
	ts := append([]string(nil), e.c.Topics...)
	for _, r := range e.s.retry {
		ts = append(ts, r.Topic)
	}
	if e.s.deadLetterTopic != "" {
		ts = append(ts, e.s.deadLetterTopic)
	}
	return ts
}

// subscriptions 返回消费者要订阅的 topic：订阅的 topic 和重试 topic。
func (e *consumerEntry) subscriptions() []string {
	ts := append([]string(nil), e.c.Topics...)
	for _, r := range e.s.retry {
		ts = append(ts, r.Topic)
	}
	return ts
}

// New 校验配置和消费者，按连接名的顺序用各自的驱动创建 Conn。consumers 是代码里注册的所有消费者，
// 它们和配置里的 queue.consumers 必须一一对应。只创建被 topic 用到的连接。
// 创建 Conn 不一定会连接后端，启动时用 CheckTopics 检查后端里的 topic。
// 某个连接创建失败时，会关闭已创建的 Conn 再返回错误。
func New(cfg Config, env Env, consumers []Consumer, opts ...Option) (*Manager, error) {
	o := options{logger: slog.Default()}
	for _, opt := range opts {
		opt(&o)
	}
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	m := &Manager{
		cfg:       cfg,
		env:       env,
		logger:    o.logger,
		conns:     make(map[string]Conn),
		topics:    make(map[string]*Topic, len(cfg.Topics)),
		reserved:  make(map[string]string),
		roles:     make(map[string]TopicRole, len(cfg.Topics)),
		consumers: make(map[string]*consumerEntry, len(consumers)),
	}
	for name := range cfg.Topics {
		m.roles[name] = RoleTopic
	}
	for name, cc := range cfg.Consumers {
		if name == DefaultConsumer {
			continue
		}
		for _, r := range cc.Retry {
			m.reserved[r.Topic], m.roles[r.Topic] = name, RoleRetry
		}
		if cc.DeadLetterTopic != nil && *cc.DeadLetterTopic != "" {
			m.reserved[*cc.DeadLetterTopic], m.roles[*cc.DeadLetterTopic] = name, RoleDeadLetter
		}
	}
	if err := m.bindConsumers(consumers); err != nil {
		return nil, err
	}

	byConn := make(map[string][]TopicSpec) // 连接名 → 声明在它上面的 topic
	for _, name := range slices.Sorted(maps.Keys(cfg.Topics)) {
		tc := cfg.Topics[name]
		byConn[tc.Connection] = append(byConn[tc.Connection], TopicSpec{Name: name, Partitions: tc.Partitions, Retention: *tc.Retention})
	}
	for _, name := range slices.Sorted(maps.Keys(byConn)) {
		conn, err := m.open(name, byConn[name])
		if err != nil {
			return nil, errors.Join(err, m.closeAll())
		}
		m.conns[name] = conn
		m.connNames = append(m.connNames, name)
	}
	for name, tc := range cfg.Topics {
		m.topics[name] = &Topic{name: name, partitions: tc.Partitions, conn: m.conns[tc.Connection]}
	}
	return m, nil
}

// open 用连接 name 的驱动创建 Conn，topics 是声明在它上面的 topic。name 必须在配置里。
func (m *Manager) open(name string, topics []TopicSpec) (Conn, error) {
	cc := m.cfg.Connections[name]
	f, _ := lookupDriver(cc.Driver) // Validate 已经保证驱动已注册
	conn, err := f(DriverConfig{
		Name:    name,
		Options: cc.Options,
		Topics:  topics,
		Env:     m.env,
		Logger:  m.logger.With(slog.String("queue_connection", name)),
	})
	if err != nil {
		return nil, fmt.Errorf("mqueue: open connection %s: %w", name, err)
	}
	return conn, nil
}

// bindConsumers 把代码里注册的消费者和配置对上：名字合法且不重复，每个消费者都有配置、每段配置都有消费者，
// 订阅的 topic 都已声明且不是重试、死信 topic，订阅的 topic 和它的重试、死信 topic 都在同一个连接上。所有错误一次返回。
func (m *Manager) bindConsumers(consumers []Consumer) error {
	var errs []error
	registered := make(map[string]bool, len(consumers))
	for _, c := range consumers {
		if err := c.Validate(); err != nil {
			errs = append(errs, err)
			continue
		}
		if registered[c.Name] {
			errs = append(errs, fmt.Errorf("%w: duplicate consumer name %q", ErrInvalidConsumer, c.Name))
			continue
		}
		registered[c.Name] = true
		if _, ok := m.cfg.Consumers[c.Name]; !ok {
			errs = append(errs, fmt.Errorf("%w: consumer %s is not configured, add queue.consumers.%s with at least dead_letter_topic",
				ErrInvalidConsumer, c.Name, c.Name))
			continue
		}
		e := &consumerEntry{c: c, s: m.cfg.consumerSettings(c.Name)}
		for _, t := range c.Topics {
			if owner, ok := m.reserved[t]; ok {
				errs = append(errs, fmt.Errorf("%w: consumer %s subscribes to %s, which is a %s topic of consumer %s",
					ErrInvalidConsumer, c.Name, t, m.roles[t], owner))
			}
		}
		for _, t := range e.topics() {
			tc, ok := m.cfg.Topics[t]
			switch {
			case !ok:
				errs = append(errs, fmt.Errorf("%w: consumer %s uses topic %s, which is not declared in queue.topics", ErrInvalidConsumer, c.Name, t))
			case e.conn == "":
				e.conn = tc.Connection
			case tc.Connection != e.conn:
				errs = append(errs, fmt.Errorf("%w: consumer %s uses topic %s on connection %s, but its other topics are on connection %s",
					ErrInvalidConsumer, c.Name, t, tc.Connection, e.conn))
			}
		}
		m.consumers[c.Name] = e
	}
	for _, name := range slices.Sorted(maps.Keys(m.cfg.Consumers)) {
		if name != DefaultConsumer && !registered[name] {
			errs = append(errs, fmt.Errorf("%w: queue.consumers.%s is configured, but no consumer named %s is registered",
				ErrInvalidConsumer, name, name))
		}
	}
	m.consumerNames = slices.Sorted(maps.Keys(m.consumers))
	return errors.Join(errs...)
}

// Topic 返回名为 name 的 topic，用来发送消息。同一个名字每次返回同一个实例。
// 没有声明时返回 ErrTopicNotFound；是重试 topic、死信 topic 时返回 ErrReservedTopic。
func (m *Manager) Topic(name string) (*Topic, error) {
	t, ok := m.topics[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrTopicNotFound, name)
	}
	if owner, ok := m.reserved[name]; ok {
		return nil, fmt.Errorf("%w: %s is a %s topic of consumer %s", ErrReservedTopic, name, m.roles[name], owner)
	}
	return t, nil
}

// MustTopic 同 Topic，出错时 panic，只在启动装配阶段使用。
func (m *Manager) MustTopic(name string) *Topic {
	t, err := m.Topic(name)
	if err != nil {
		panic(err)
	}
	return t
}

// Conn 返回名为 name 的连接，给命令行工具和测试直接读写后端用，如查看死信；业务代码用 Topic 发送、用 Consumer 处理。
// 没有这个连接，或者它没有被任何 topic 用到时返回 ErrConnNotFound。
func (m *Manager) Conn(name string) (Conn, error) {
	c, ok := m.conns[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrConnNotFound, name)
	}
	return c, nil
}

// Connections 返回配置里所有连接的名字，排好序，包括没有被 topic 用到、没有创建 Conn 的连接。
func (m *Manager) Connections() []string {
	return slices.Sorted(maps.Keys(m.cfg.Connections))
}

// Consumers 返回排好序的消费者名。
func (m *Manager) Consumers() []string {
	return slices.Clone(m.consumerNames)
}

// ConsumerTopics 返回消费者 name 要读写的所有 topic：订阅的 topic、重试 topic、死信 topic。
// 没有这个消费者时返回 ErrConsumerNotFound。
func (m *Manager) ConsumerTopics(name string) ([]string, error) {
	e, ok := m.consumers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrConsumerNotFound, name)
	}
	return e.topics(), nil
}

// ConsumerInfos 返回所有消费者用到的连接和 topic，按消费者名排序。
func (m *Manager) ConsumerInfos() []ConsumerInfo {
	infos := make([]ConsumerInfo, len(m.consumerNames))
	for i, name := range m.consumerNames {
		e := m.consumers[name]
		infos[i] = ConsumerInfo{
			Name:            name,
			Connection:      e.conn,
			Topics:          slices.Clone(e.c.Topics),
			Retry:           slices.Clone(e.s.retry),
			DeadLetterTopic: e.s.deadLetterTopic,
		}
	}
	return infos
}

// Topics 返回所有声明的 topic 的配置和它们在后端里的实际情况，按 topic 名排序。
func (m *Manager) Topics(ctx context.Context) ([]TopicInfo, error) {
	names := slices.Sorted(maps.Keys(m.cfg.Topics))
	statuses, err := m.statuses(ctx, names)
	if err != nil {
		return nil, err
	}
	infos := make([]TopicInfo, len(names))
	for i, name := range names {
		tc := m.cfg.Topics[name]
		infos[i] = TopicInfo{
			TopicSpec:  TopicSpec{Name: name, Partitions: tc.Partitions, Retention: *tc.Retention},
			Connection: tc.Connection,
			Role:       m.roles[name],
			Consumer:   m.reserved[name],
			Status:     statuses[name],
		}
	}
	return infos, nil
}

// CheckTopics 检查 names 里的 topic 在后端里存在、分区数和配置一致，names 为空时检查所有声明的 topic。
// 不满足时返回包装了 ErrTopicMismatch 的错误，所有问题一次返回；names 里有没声明的 topic 时返回 ErrTopicNotFound。
func (m *Manager) CheckTopics(ctx context.Context, names ...string) error {
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(m.cfg.Topics))
	}
	statuses, err := m.statuses(ctx, names)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		st, want := statuses[name], m.cfg.Topics[name].Partitions
		switch {
		case !st.Exists:
			errs = append(errs, fmt.Errorf("%w: topic %s does not exist, create it with %d partitions", ErrTopicMismatch, name, want))
		case st.Partitions != want:
			errs = append(errs, fmt.Errorf("%w: topic %s has %d partitions, but queue.topics.%s.partitions is %d",
				ErrTopicMismatch, name, st.Partitions, name, want))
		}
	}
	return errors.Join(errs...)
}

// statuses 按连接分组查询 names 里每个 topic 的实际情况，返回 topic 名 → 实际情况。
func (m *Manager) statuses(ctx context.Context, names []string) (map[string]TopicStatus, error) {
	byConn := make(map[string][]string)
	for _, name := range names {
		tc, ok := m.cfg.Topics[name]
		if !ok {
			return nil, fmt.Errorf("%w: %s", ErrTopicNotFound, name)
		}
		byConn[tc.Connection] = append(byConn[tc.Connection], name)
	}
	out := make(map[string]TopicStatus, len(names))
	for _, conn := range slices.Sorted(maps.Keys(byConn)) {
		sts, err := m.conns[conn].Topics(ctx, byConn[conn])
		if err != nil {
			return nil, fmt.Errorf("mqueue: describe topics on connection %s: %w", conn, err)
		}
		for _, st := range sts {
			out[st.Name] = st
		}
	}
	return out, nil
}

// CreateTopics 在各个连接上建出还不存在的 topic，已经存在的跳过（分区数不一致时也不改，由 CheckTopics 报告），
// 可以重复调用。names 是要建的 topic，为空时是所有声明的 topic；names 里有没声明的 topic 时返回 ErrTopicNotFound，
// 什么都不建。驱动不负责建 topic（如 Kafka）时，返回的错误包装 ErrUnsupported；各连接的错误一次返回。
func (m *Manager) CreateTopics(ctx context.Context, names ...string) error {
	if len(names) == 0 {
		names = slices.Sorted(maps.Keys(m.cfg.Topics))
	}
	byConn := make(map[string][]TopicSpec)
	for _, name := range names {
		tc, ok := m.cfg.Topics[name]
		if !ok {
			return fmt.Errorf("%w: %s", ErrTopicNotFound, name)
		}
		byConn[tc.Connection] = append(byConn[tc.Connection], TopicSpec{Name: name, Partitions: tc.Partitions, Retention: *tc.Retention})
	}
	var errs []error
	for _, conn := range slices.Sorted(maps.Keys(byConn)) {
		if err := m.conns[conn].CreateTopics(ctx, byConn[conn]); err != nil {
			errs = append(errs, fmt.Errorf("mqueue: create topics on connection %s: %w", conn, err))
		}
	}
	return errors.Join(errs...)
}

// CreateTopic 在连接 conn 上按 spec 的名字和分区数建一个 topic，不要求它在配置里声明：给先建 topic、
// 后补配置的流程用（queue topic create --connection --partitions）。返回 topic 是不是这次建的：
// 已经存在、分区数和 spec 一致时什么都不做，返回 false；已经存在而分区数不一致时不改它，返回错误。
//
// 名字或分区数不合法时返回错误。topic 在配置里声明了时，conn 和分区数必须和配置一致，否则返回包装
// ErrTopicMismatch 的错误：不建出和配置对不上的 topic。conn 是配置里的任何一个连接，没有这个连接时返回
// ErrConnNotFound；它还没有被声明的 topic 用到、没有创建 Conn 时，临时创建一个，用完关闭。
// 驱动不负责建 topic 时，返回的错误包装 ErrUnsupported。
func (m *Manager) CreateTopic(ctx context.Context, conn string, spec TopicSpec) (created bool, err error) {
	if !validTopicName(spec.Name) {
		return false, fmt.Errorf("mqueue: invalid topic name %q, must match [a-z][a-z0-9_]* and be at most %d characters", spec.Name, maxTopicName)
	}
	if spec.Partitions < 1 {
		return false, fmt.Errorf("mqueue: topic %s: partitions must be at least 1", spec.Name)
	}
	if tc, ok := m.cfg.Topics[spec.Name]; ok && (tc.Connection != conn || tc.Partitions != spec.Partitions) {
		return false, fmt.Errorf("%w: topic %s is declared on connection %s with %d partitions", ErrTopicMismatch, spec.Name, tc.Connection, tc.Partitions)
	}
	c, ok := m.conns[conn]
	if !ok {
		if _, ok := m.cfg.Connections[conn]; !ok {
			return false, fmt.Errorf("%w: %s", ErrConnNotFound, conn)
		}
		if c, err = m.open(conn, []TopicSpec{spec}); err != nil {
			return false, err
		}
		defer func() { err = errors.Join(err, c.Close()) }()
	}
	sts, err := c.Topics(ctx, []string{spec.Name})
	if err != nil {
		return false, fmt.Errorf("mqueue: describe topic %s on connection %s: %w", spec.Name, conn, err)
	}
	for _, st := range sts {
		switch {
		case st.Name != spec.Name || !st.Exists:
		case st.Partitions != spec.Partitions:
			return false, fmt.Errorf("mqueue: topic %s already has %d partitions on connection %s, not %d: existing topics are not changed",
				spec.Name, st.Partitions, conn, spec.Partitions)
		default:
			return false, nil
		}
	}
	if err := c.CreateTopics(ctx, []TopicSpec{spec}); err != nil {
		return false, fmt.Errorf("mqueue: create topic %s on connection %s: %w", spec.Name, conn, err)
	}
	return true, nil
}

// Lag 返回消费者 name 在它订阅的 topic 和重试 topic 上的积压，按 topic、分区排序。
func (m *Manager) Lag(ctx context.Context, name string) ([]PartitionLag, error) {
	e, ok := m.consumers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrConsumerNotFound, name)
	}
	lags, err := m.conns[e.conn].Lag(ctx, name, e.subscriptions())
	if err != nil {
		return nil, fmt.Errorf("mqueue: lag of consumer %s: %w", name, err)
	}
	return lags, nil
}

// Close 关闭所有连接，多次调用安全，之后的调用返回第一次的结果。关闭前要先停止 Run。
func (m *Manager) Close() error {
	m.closeOnce.Do(func() {
		m.closeErr = m.closeAll()
	})
	return m.closeErr
}

// closeAll 按创建的相反顺序关闭已创建的 Conn，汇总所有错误。
func (m *Manager) closeAll() error {
	var errs []error
	for _, name := range slices.Backward(m.connNames) {
		if err := m.conns[name].Close(); err != nil {
			errs = append(errs, fmt.Errorf("mqueue: close connection %s: %w", name, err))
		}
	}
	return errors.Join(errs...)
}
