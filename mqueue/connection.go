package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"sync"
	"time"
)

// Connection 是 queue 段的一个连接，对应一个后端。它是入口：在它上面取生产者、注册消费者，
// 也在它上面查看和建 topic、消费组，处理死信。可以并发使用。
type Connection struct {
	name   string
	driver string
	conn   Conn
	logger *slog.Logger

	topics     []TopicSpec          // 声明的 topic，按配置的顺序
	topicIndex map[string]TopicSpec // topic 名 → 声明
	deadTopics map[string]string    // 死信 topic → 所属的消费组
	producers  map[string]*Producer // 生产者名 → 生产者
	groups     []*group             // 消费组，按配置的顺序
	groupIndex map[string]*group    // group_id → 消费组

	mu        sync.Mutex
	consumers map[string]*Consumer // group_id → 注册的消费者
}

// group 是配置里的一个消费组，各项已经通过校验。
type group struct {
	id             string
	topics         []string
	reset          OffsetReset
	sessionTimeout time.Duration
	commitInterval time.Duration
	handleTimeout  time.Duration
	attempts       int
	backoff        time.Duration
	onExhausted    OnExhausted
	deadTopic      string // 死信 topic，on_exhausted 是 drop 时为空
	deadGroup      string // 死信消费组，on_exhausted 是 drop 时为空
}

// readsAndWrites 返回消费组运行时要读写的所有 topic：订阅的，加上死信 topic。
func (g *group) readsAndWrites() []string {
	ts := slices.Clone(g.topics)
	if g.deadTopic != "" {
		ts = append(ts, g.deadTopic)
	}
	return ts
}

// TopicInfo 是一个声明的 topic 和它在后端里的实际情况。
type TopicInfo struct {
	TopicSpec
	// Connection 是所在的连接名。
	Connection string
	// Status 是 topic 在后端里的实际情况。
	Status TopicStatus
}

// GroupInfo 是配置里的一个消费组，运维照着它建消费组、给权限。
type GroupInfo struct {
	// GroupID 是消费组 ID。
	GroupID string
	// Connection 是所在的连接名。
	Connection string
	// Topics 是订阅的 topic，按配置的顺序。
	Topics []string
	// AutoOffsetReset 是还没有提交过位置的分区从哪里开始读。
	AutoOffsetReset OffsetReset
	// OnExhausted 是处理次数用完之后怎么办。
	OnExhausted OnExhausted
	// DeadLetterTopic 是死信 topic，OnExhausted 是 ExhaustedDrop 时为空。
	DeadLetterTopic string
	// DeadLetterGroupID 是死信消费组，OnExhausted 是 ExhaustedDrop 时为空。
	DeadLetterGroupID string
}

// GroupSpec 是建一个配置里没有的消费组要的参数，见 Connection.CreateGroupSpec。
type GroupSpec struct {
	// GroupID 是消费组 ID。
	GroupID string
	// Topics 是订阅的 topic。
	Topics []string
	// AutoOffsetReset 决定起始位置：OffsetEarliest 是还保留着的最早一条，OffsetLatest 是这一刻的末尾。
	AutoOffsetReset OffsetReset
}

// newConnection 按 cc 创建连接，cc 已经通过校验。
func newConnection(cc ConnectionConfig, env Env, logger *slog.Logger) (*Connection, error) {
	c := &Connection{
		name:       cc.Name,
		driver:     cc.Connection.Driver,
		logger:     logger.With(slog.String("connection", cc.Name)),
		topicIndex: make(map[string]TopicSpec, len(cc.Topics)),
		deadTopics: make(map[string]string),
		producers:  make(map[string]*Producer, len(cc.Producers)),
		groupIndex: make(map[string]*group, len(cc.Consumers)),
		consumers:  make(map[string]*Consumer),
	}
	for _, tc := range cc.Topics {
		spec := TopicSpec{Name: tc.Name, Partitions: *tc.Partitions, Retention: *tc.Retention}
		c.topics = append(c.topics, spec)
		c.topicIndex[spec.Name] = spec
	}
	specs := make([]ProducerSpec, len(cc.Producers))
	for i, pc := range cc.Producers {
		specs[i] = ProducerSpec{Name: pc.Name, DeliveryTimeout: *pc.DeliveryTimeout, Options: pc.Options}
		c.producers[pc.Name] = &Producer{conn: c, name: pc.Name, timeout: *pc.DeliveryTimeout}
	}
	for _, gc := range cc.Consumers {
		g := &group{
			id:             gc.GroupID,
			topics:         slices.Clone(gc.Topics),
			reset:          OffsetReset(gc.AutoOffsetReset),
			sessionTimeout: *gc.SessionTimeout,
			commitInterval: *gc.AutoCommitInterval,
			handleTimeout:  *gc.HandleTimeout,
			attempts:       *gc.Attempts,
			backoff:        *gc.Backoff,
			onExhausted:    OnExhausted(gc.OnExhausted),
			deadTopic:      gc.DeadLetterTopic,
			deadGroup:      gc.DeadLetterGroupID,
		}
		c.groups = append(c.groups, g)
		c.groupIndex[g.id] = g
		if g.deadTopic != "" {
			c.deadTopics[g.deadTopic] = g.id
		}
	}
	d, _ := lookupDriver(c.driver) // Validate 已经保证驱动已注册
	conn, err := d.Open(DriverConfig{
		Name:      c.name,
		Options:   cc.Connection.Options,
		Topics:    slices.Clone(c.topics),
		Producers: specs,
		Env:       env,
		Logger:    c.logger,
	})
	if err != nil {
		return nil, err
	}
	c.conn = conn
	return c, nil
}

// Name 返回连接名。
func (c *Connection) Name() string { return c.name }

// Driver 返回连接的后端：kafka 或 database。
func (c *Connection) Driver() string { return c.driver }

// Producer 返回配置里名为 name 的生产者，同一个名字每次返回同一个实例；这个连接的配置里没有时返回 ErrProducerNotFound。
func (c *Connection) Producer(name string) (*Producer, error) {
	p, ok := c.producers[name]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not in queue[%s].producers", ErrProducerNotFound, name, c.name)
	}
	return p, nil
}

// MustProducer 同 Producer，出错时 panic，只在启动装配阶段使用。
func (c *Connection) MustProducer(name string) *Producer {
	p, err := c.Producer(name)
	if err != nil {
		panic(err)
	}
	return p
}

// Consumer 给配置里 group_id 为 groupID 的消费组注册处理函数 h，返回建出的消费者。订阅哪些 topic、失败了怎么办都在配置里，
// 代码只给 group_id 和处理函数；订阅了多个 topic 时处理函数按 TopicMessage.Topic 区分。
// 消费者不会自己开始消费，Manager.Run（queue consumer run）才运行它。
//
// 这个连接的配置里没有 groupID 时返回 ErrGroupNotFound；h 为 nil、同一个消费组注册第二次时返回包装 ErrInvalidConsumer 的错误。
// 配置里的每个消费组都要注册，见 Manager.CheckConsumers。
func (c *Connection) Consumer(groupID string, h Handler) (*Consumer, error) {
	g, ok := c.groupIndex[groupID]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not in queue[%s].consumers", ErrGroupNotFound, groupID, c.name)
	}
	if h == nil {
		return nil, fmt.Errorf("%w: the handler of consumer group %s on connection %s is nil", ErrInvalidConsumer, groupID, c.name)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, dup := c.consumers[groupID]; dup {
		return nil, fmt.Errorf("%w: consumer group %s on connection %s is registered twice, one group has one handler", ErrInvalidConsumer, groupID, c.name)
	}
	cs := &Consumer{conn: c, g: g, handler: h}
	c.consumers[groupID] = cs
	return cs, nil
}

// MustConsumer 同 Consumer，出错时 panic，只在启动装配阶段使用。
func (c *Connection) MustConsumer(groupID string, h Handler) *Consumer {
	cs, err := c.Consumer(groupID, h)
	if err != nil {
		panic(err)
	}
	return cs
}

// Consumers 返回这个连接上已经注册的消费者，按配置里消费组的顺序。
func (c *Connection) Consumers() []*Consumer {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]*Consumer, 0, len(c.consumers))
	for _, g := range c.groups {
		if cs, ok := c.consumers[g.id]; ok {
			out = append(out, cs)
		}
	}
	return out
}

// registered 报告消费组 groupID 有没有注册消费者。
func (c *Connection) registered(groupID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.consumers[groupID]
	return ok
}

// consumer 返回消费组 groupID 注册的消费者，没有注册时返回 nil。
func (c *Connection) consumer(groupID string) *Consumer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.consumers[groupID]
}

// TopicSpecs 返回这个连接上声明的 topic，按配置的顺序，不读后端。
func (c *Connection) TopicSpecs() []TopicSpec {
	return slices.Clone(c.topics)
}

// Topics 返回这个连接上声明的 topic 和它们在后端里的实际情况，按配置的顺序。
func (c *Connection) Topics(ctx context.Context) ([]TopicInfo, error) {
	names := make([]string, len(c.topics))
	for i, t := range c.topics {
		names[i] = t.Name
	}
	statuses, err := c.statuses(ctx, names)
	if err != nil {
		return nil, err
	}
	infos := make([]TopicInfo, len(c.topics))
	for i, t := range c.topics {
		infos[i] = TopicInfo{TopicSpec: t, Connection: c.name, Status: statuses[i]}
	}
	return infos, nil
}

// statuses 返回 names 里每个 topic 在后端里的实际情况，顺序和 names 一致。
func (c *Connection) statuses(ctx context.Context, names []string) ([]TopicStatus, error) {
	if len(names) == 0 {
		return nil, nil
	}
	sts, err := c.conn.Topics(ctx, names)
	if err != nil {
		return nil, fmt.Errorf("mqueue: describe topics on connection %s: %w", c.name, err)
	}
	if len(sts) != len(names) {
		return nil, fmt.Errorf("mqueue: describe topics on connection %s: driver returned %d topics for %d names", c.name, len(sts), len(names))
	}
	return sts, nil
}

// requireTopics 检查 names 里的 topic 在后端里都存在，缺的一次报全，返回包装 ErrTopicNotFound 的错误。
func (c *Connection) requireTopics(ctx context.Context, names []string) error {
	names = slices.Compact(slices.Sorted(slices.Values(names)))
	sts, err := c.statuses(ctx, names)
	if err != nil {
		return err
	}
	var errs []error
	for _, st := range sts {
		if !st.Exists {
			errs = append(errs, fmt.Errorf("%w: topic %s on connection %s, create it with queue topic create", ErrTopicNotFound, st.Name, c.name))
		}
	}
	return errors.Join(errs...)
}

// spec 返回声明的 topic name，没有声明时返回 ErrTopicNotAllowed。
func (c *Connection) spec(name string) (TopicSpec, error) {
	t, ok := c.topicIndex[name]
	if !ok {
		return TopicSpec{}, fmt.Errorf("%w: %q is not declared in queue[%s].topics", ErrTopicNotAllowed, name, c.name)
	}
	return t, nil
}

// CreateTopic 按配置的分区数和保留时间在后端里建出声明的 topic name，返回是不是这次建的。已经存在时什么都不做，
// 返回 false，哪怕分区数、保留时间和配置不一样，所以可以重复调用。没有声明这个 topic 时返回 ErrTopicNotAllowed；
// 后端拒绝（如账号没有权限）时返回后端的错误。
func (c *Connection) CreateTopic(ctx context.Context, name string) (bool, error) {
	spec, err := c.spec(name)
	if err != nil {
		return false, err
	}
	return c.createTopic(ctx, spec)
}

// CreateTopicSQL 返回建声明的 topic name 的 SQL，不连后端、不执行，交给 DBA 执行。只有数据库后端有；
// 别的后端返回包装 ErrUnsupported 的错误。
func (c *Connection) CreateTopicSQL(name string) ([]string, error) {
	spec, err := c.spec(name)
	if err != nil {
		return nil, err
	}
	return c.createTopicSQL(spec)
}

// CheckTopicSpec 按声明 topic 的规则校验 spec，不连后端：名字符合后端的限制，分区数至少为 1，保留时间不为负。
// 所有错误一次返回。
func (c *Connection) CheckTopicSpec(spec TopicSpec) error {
	var errs []error
	if err := checkTopicName(c.driver, spec.Name); err != nil {
		errs = append(errs, fmt.Errorf("name: %w", err))
	}
	if spec.Partitions < 1 {
		errs = append(errs, errors.New("partitions: must be at least 1"))
	}
	if spec.Retention < 0 {
		errs = append(errs, errors.New("retention: must not be negative, 0 means forever"))
	}
	for i, err := range errs {
		errs[i] = fmt.Errorf("mqueue: topic %q on connection %s: %w", spec.Name, c.name, err)
	}
	return errors.Join(errs...)
}

// CreateTopicSpec 同 CreateTopic，但按 spec 建，topic 不必在配置里声明：先建出 topic，再把它加进配置。
// spec 先用 CheckTopicSpec 校验。
func (c *Connection) CreateTopicSpec(ctx context.Context, spec TopicSpec) (bool, error) {
	if err := c.CheckTopicSpec(spec); err != nil {
		return false, err
	}
	return c.createTopic(ctx, spec)
}

// CreateTopicSpecSQL 同 CreateTopicSQL，但按 spec 生成，topic 不必在配置里声明。spec 先用 CheckTopicSpec 校验。
func (c *Connection) CreateTopicSpecSQL(spec TopicSpec) ([]string, error) {
	if err := c.CheckTopicSpec(spec); err != nil {
		return nil, err
	}
	return c.createTopicSQL(spec)
}

// createTopic 在后端里建 spec，见 CreateTopic。
func (c *Connection) createTopic(ctx context.Context, spec TopicSpec) (bool, error) {
	created, err := c.conn.CreateTopic(ctx, spec)
	if err != nil {
		return false, fmt.Errorf("mqueue: create topic %s on connection %s: %w", spec.Name, c.name, err)
	}
	return created, nil
}

// createTopicSQL 返回建 spec 的 SQL，见 CreateTopicSQL。
func (c *Connection) createTopicSQL(spec TopicSpec) ([]string, error) {
	p, ok := c.conn.(SQLPrinter)
	if !ok {
		return nil, fmt.Errorf("%w: connection %s (driver %s) has no SQL to print", ErrUnsupported, c.name, c.driver)
	}
	return p.CreateTopicSQL(spec)
}

// Groups 返回这个连接上配置的消费组，按配置的顺序，不读后端。
func (c *Connection) Groups() []GroupInfo {
	infos := make([]GroupInfo, len(c.groups))
	for i, g := range c.groups {
		infos[i] = c.groupInfo(g)
	}
	return infos
}

// groupInfo 把消费组转成 GroupInfo。
func (c *Connection) groupInfo(g *group) GroupInfo {
	return GroupInfo{
		GroupID:           g.id,
		Connection:        c.name,
		Topics:            slices.Clone(g.topics),
		AutoOffsetReset:   g.reset,
		OnExhausted:       g.onExhausted,
		DeadLetterTopic:   g.deadTopic,
		DeadLetterGroupID: g.deadGroup,
	}
}

// group 返回配置里的消费组 groupID，没有时返回 ErrGroupNotFound。
func (c *Connection) group(groupID string) (*group, error) {
	g, ok := c.groupIndex[groupID]
	if !ok {
		return nil, fmt.Errorf("%w: %q is not in queue[%s].consumers", ErrGroupNotFound, groupID, c.name)
	}
	return g, nil
}

// CreateGroup 给消费组 groupID 在它订阅的每个分区上定下起始位置：auto_offset_reset 是 earliest 时是还保留着的最早一条，
// latest 时是这一刻的末尾。有死信的，死信消费组一起建，从死信 topic 的最早一条开始。已经有位置的分区不动，
// 所以可以重复调用；分别返回这次在订阅的 topic 上、在死信 topic 上（给死信消费组）定下位置的分区数。
// Kafka 上消费组有成员在运行时什么都不做：分区已经由运行中的成员定了。
// 订阅的 topic、死信 topic 在后端里不存在时返回 ErrTopicNotFound。
func (c *Connection) CreateGroup(ctx context.Context, groupID string) (partitions, deadLetter int, err error) {
	g, err := c.group(groupID)
	if err != nil {
		return 0, 0, err
	}
	if err := c.requireTopics(ctx, g.readsAndWrites()); err != nil {
		return 0, 0, err
	}
	partitions, err = c.initOffsets(ctx, g.id, g.topics, g.reset)
	if err != nil {
		return 0, 0, err
	}
	if g.deadGroup != "" {
		deadLetter, err = c.conn.InitOffsets(ctx, g.deadGroup, []string{g.deadTopic}, OffsetEarliest)
		if err != nil {
			return partitions, 0, fmt.Errorf("mqueue: create dead letter group %s on connection %s: %w", g.deadGroup, c.name, err)
		}
	}
	return partitions, deadLetter, nil
}

// CreateGroupSQL 返回给消费组 groupID 和它的死信消费组定下起始位置的 SQL，不连后端、不执行，交给 DBA 执行。
// 位置在执行的那一刻才算。只有数据库后端有；别的后端返回包装 ErrUnsupported 的错误。
func (c *Connection) CreateGroupSQL(groupID string) ([]string, error) {
	g, err := c.group(groupID)
	if err != nil {
		return nil, err
	}
	p, ok := c.conn.(SQLPrinter)
	if !ok {
		return nil, fmt.Errorf("%w: connection %s (driver %s) has no SQL to print", ErrUnsupported, c.name, c.driver)
	}
	stmts, err := p.InitOffsetsSQL(g.id, g.topics, g.reset)
	if err != nil {
		return nil, err
	}
	if g.deadGroup != "" {
		dead, err := p.InitOffsetsSQL(g.deadGroup, []string{g.deadTopic}, OffsetEarliest)
		if err != nil {
			return nil, err
		}
		stmts = append(stmts, dead...)
	}
	return stmts, nil
}

// CheckGroupSpec 按配置里消费组的规则校验 spec，不连后端：group_id 符合后端的限制，至少订阅一个 topic，
// topic 名符合后端的限制、没有重复，auto_offset_reset 是 earliest 或 latest。订阅的 topic 不必在配置里声明。
// 所有错误一次返回。
func (c *Connection) CheckGroupSpec(spec GroupSpec) error {
	var errs []error
	if err := checkName(spec.GroupID); err != nil {
		errs = append(errs, fmt.Errorf("group_id: %w", err))
	} else if d, ok := lookupDriver(c.driver); ok {
		if err := d.ValidateGroup(spec.GroupID); err != nil {
			errs = append(errs, fmt.Errorf("group_id: %w", err))
		}
	}
	if len(spec.Topics) == 0 {
		errs = append(errs, errors.New("topics: required, at least one topic"))
	}
	for i, t := range spec.Topics {
		if err := checkTopicName(c.driver, t); err != nil {
			errs = append(errs, fmt.Errorf("topics[%d]: %w", i, err))
		} else if slices.Contains(spec.Topics[:i], t) {
			errs = append(errs, fmt.Errorf("topics[%d]: duplicate topic %q", i, t))
		}
	}
	if r := spec.AutoOffsetReset; r != OffsetEarliest && r != OffsetLatest {
		errs = append(errs, fmt.Errorf("auto_offset_reset: invalid value %q, must be earliest or latest", r))
	}
	for i, err := range errs {
		errs[i] = fmt.Errorf("mqueue: consumer group %q on connection %s: %w", spec.GroupID, c.name, err)
	}
	return errors.Join(errs...)
}

// CreateGroupSpec 同 CreateGroup，但按 spec 建，消费组不必在配置里：在 spec.Topics 的每个分区上定下起始位置，
// 没有死信消费组。要给一个死信消费组定下位置时，把它当作订阅死信 topic、从 earliest 开始的消费组来建。
// spec 先用 CheckGroupSpec 校验；订阅的 topic 在后端里不存在时返回 ErrTopicNotFound。
func (c *Connection) CreateGroupSpec(ctx context.Context, spec GroupSpec) (int, error) {
	if err := c.CheckGroupSpec(spec); err != nil {
		return 0, err
	}
	if err := c.requireTopics(ctx, spec.Topics); err != nil {
		return 0, err
	}
	return c.initOffsets(ctx, spec.GroupID, spec.Topics, spec.AutoOffsetReset)
}

// CreateGroupSpecSQL 同 CreateGroupSQL，但按 spec 生成，消费组不必在配置里。spec 先用 CheckGroupSpec 校验。
func (c *Connection) CreateGroupSpecSQL(spec GroupSpec) ([]string, error) {
	if err := c.CheckGroupSpec(spec); err != nil {
		return nil, err
	}
	p, ok := c.conn.(SQLPrinter)
	if !ok {
		return nil, fmt.Errorf("%w: connection %s (driver %s) has no SQL to print", ErrUnsupported, c.name, c.driver)
	}
	return p.InitOffsetsSQL(spec.GroupID, spec.Topics, spec.AutoOffsetReset)
}

// initOffsets 给消费组 id 在 topics 的每个分区上定下起始位置，见 CreateGroup。
func (c *Connection) initOffsets(ctx context.Context, id string, topics []string, reset OffsetReset) (int, error) {
	n, err := c.conn.InitOffsets(ctx, id, topics, reset)
	if err != nil {
		return 0, fmt.Errorf("mqueue: create consumer group %s on connection %s: %w", id, c.name, err)
	}
	return n, nil
}

// Lag 返回消费组 groupID 在它订阅的 topic 各分区上已提交的位置和积压，按 topic、分区排序。待处理的死信见 DeadLetterPending。
func (c *Connection) Lag(ctx context.Context, groupID string) ([]PartitionLag, error) {
	g, err := c.group(groupID)
	if err != nil {
		return nil, err
	}
	lags, err := c.conn.Lag(ctx, g.id, g.topics)
	if err != nil {
		return nil, fmt.Errorf("mqueue: lag of consumer group %s on connection %s: %w", g.id, c.name, err)
	}
	return lags, nil
}
