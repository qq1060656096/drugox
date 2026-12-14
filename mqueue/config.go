package mqueue

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"time"
)

// DefaultConsumer 是 consumers 里默认配置的名字，不是一个消费者，消费者也不能叫这个名字。
const DefaultConsumer = "default"

const (
	// maxTopicName 是 topic 名的最大长度，和 Kafka 的限制一致。
	maxTopicName = 249
	// maxConsumerName 是消费者名的最大长度，和模块名一致。
	maxConsumerName = 64
)

// nameRE 是合法的连接名、topic 名、消费者名：小写字母开头，只包含小写字母、数字、下划线。
var nameRE = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// Config 是队列配置，对应配置文件的 queue 段。
type Config struct {
	// Connections 是连接名 → 连接配置。
	Connections map[string]ConnectionConfig `mapstructure:"connections"`
	// Topics 是 topic 名 → topic 配置。程序读写的每一个 topic（业务、重试、死信）都要在这里声明，
	// topic 名就是后端里的实际名字。
	Topics map[string]TopicConfig `mapstructure:"topics"`
	// Consumers 是消费者名 → 消费者配置。DefaultConsumer 是所有消费者的默认值，其他是各个消费者要覆盖的项。
	Consumers map[string]ConsumerConfig `mapstructure:"consumers"`
}

// ConnectionConfig 是一个连接的配置。
type ConnectionConfig struct {
	// Driver 是驱动名，如 kafka、database。
	Driver string `mapstructure:"driver"`
	// Options 收集其余的 key，是驱动自己的参数。
	Options map[string]any `mapstructure:",remain"`
}

// TopicConfig 是一个 topic 的配置，三项都必填。
type TopicConfig struct {
	// Connection 是 topic 所在的连接名。
	Connection string `mapstructure:"connection"`
	// Partitions 是分区数，必须和实际 topic 的分区数一致。
	Partitions int `mapstructure:"partitions"`
	// Retention 是保留时间，0 表示永久保留。由驱动自己清理旧消息时使用；
	// Kafka 驱动不使用，保留时间由运维建 topic 时设置。
	Retention *time.Duration `mapstructure:"retention"`
}

// ConsumerConfig 是一个消费者的配置。指针字段为 nil 表示配置里没写：DefaultConsumer 里六项都必须写，
// 其他消费者没写的项用 DefaultConsumer 的值。Retry、DeadLetterTopic 只能写在各个消费者里。
type ConsumerConfig struct {
	// Start 是新消费组开始读的位置：earliest 或 latest。
	Start *Start `mapstructure:"start"`
	// SessionTimeout 是实例多久没有心跳就算挂了，它的分区要交给别的实例，必须大于 0。
	SessionTimeout *time.Duration `mapstructure:"session_timeout"`
	// HandleTimeout 是单条消息的处理超时，超时算处理失败，必须大于 0。
	HandleTimeout *time.Duration `mapstructure:"handle_timeout"`
	// Attempts 是原地处理的次数，包括第一次，至少为 1。
	Attempts *int `mapstructure:"attempts"`
	// Backoff 是原地重试的间隔，每次翻倍，不能为负。
	Backoff *time.Duration `mapstructure:"backoff"`
	// CommitInterval 是多久提交一次处理进度，0 表示每条处理成功后立即提交，不能为负。
	CommitInterval *time.Duration `mapstructure:"commit_interval"`
	// Retry 是原地都失败后依次进入的重试 topic，没写表示没有重试 topic。
	Retry []RetryConfig `mapstructure:"retry"`
	// DeadLetterTopic 是死信 topic，每个消费者都必须写；写空字符串表示不要死信，
	// 重试都失败后记一条 error 日志并丢弃消息。
	DeadLetterTopic *string `mapstructure:"dead_letter_topic"`
}

// RetryConfig 是一档重试。
type RetryConfig struct {
	// Delay 是消息写进重试 topic 之后过多久再处理，必须大于 0。
	Delay time.Duration `mapstructure:"delay"`
	// Topic 是这一档的重试 topic，要在 topics 里声明。
	Topic string `mapstructure:"topic"`
}

// Validate 校验配置本身，所有错误用 errors.Join 一次返回，每条错误都带配置路径，如 queue.topics.orders.partitions: required。
// 和代码里注册的消费者对照的校验在 New 里做；驱动自己的参数在 New 创建 Conn 时校验。
func (c Config) Validate() error {
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(c.Connections)) {
		path := "queue.connections." + name
		if !nameRE.MatchString(name) {
			errs = append(errs, fmt.Errorf("%s: invalid connection name, must match [a-z][a-z0-9_]*", path))
		}
		switch d := c.Connections[name].Driver; {
		case d == "":
			errs = append(errs, fmt.Errorf("%s.driver: required", path))
		default:
			if _, ok := lookupDriver(d); !ok {
				errs = append(errs, fmt.Errorf("%s.driver: %w %q", path, ErrUnknownDriver, d))
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(c.Topics)) {
		errs = append(errs, c.validateTopic(name)...)
	}
	return errors.Join(append(errs, c.validateConsumers()...)...)
}

// validTopicName 报告 name 是不是合法的 topic 名：匹配 nameRE，不超过 maxTopicName 个字符。
func validTopicName(name string) bool {
	return nameRE.MatchString(name) && len(name) <= maxTopicName
}

// validateTopic 校验一个 topic 的配置。
func (c Config) validateTopic(name string) []error {
	path := "queue.topics." + name
	tc := c.Topics[name]
	var errs []error
	if !validTopicName(name) {
		errs = append(errs, fmt.Errorf("%s: invalid topic name, must match [a-z][a-z0-9_]* and be at most %d characters", path, maxTopicName))
	}
	switch _, ok := c.Connections[tc.Connection]; {
	case tc.Connection == "":
		errs = append(errs, fmt.Errorf("%s.connection: required", path))
	case !ok:
		errs = append(errs, fmt.Errorf("%s.connection: unknown connection %q", path, tc.Connection))
	}
	if tc.Partitions < 1 {
		errs = append(errs, fmt.Errorf("%s.partitions: required, must be at least 1", path))
	}
	switch {
	case tc.Retention == nil:
		errs = append(errs, fmt.Errorf("%s.retention: required, 0 means forever", path))
	case *tc.Retention < 0:
		errs = append(errs, fmt.Errorf("%s.retention: must not be negative", path))
	}
	return errs
}

// validateConsumers 校验 consumers：有消费者时必须有 default，default 必须写全六项且不能写 retry、dead_letter_topic；
// 每个消费者必须写 dead_letter_topic；重试 topic、死信 topic 必须已经声明，并且只能属于一个消费者的一个位置。
func (c Config) validateConsumers() []error {
	var errs []error
	def, ok := c.Consumers[DefaultConsumer]
	if !ok {
		if len(c.Consumers) > 0 {
			errs = append(errs, errors.New("queue.consumers.default: required"))
		}
	} else {
		path := "queue.consumers." + DefaultConsumer
		errs = append(errs, def.validateFields(path, true)...)
		if def.Retry != nil {
			errs = append(errs, fmt.Errorf("%s.retry: not allowed in default, set it on each consumer", path))
		}
		if def.DeadLetterTopic != nil {
			errs = append(errs, fmt.Errorf("%s.dead_letter_topic: not allowed in default, set it on each consumer", path))
		}
	}

	used := make(map[string]string) // 已经用作重试、死信的 topic → 用到它的配置路径
	use := func(path, topic string) {
		if _, ok := c.Topics[topic]; !ok {
			errs = append(errs, fmt.Errorf("%s: unknown topic %q, declare it in queue.topics", path, topic))
			return
		}
		if prev, dup := used[topic]; dup {
			errs = append(errs, fmt.Errorf("%s: topic %q is already used by %s", path, topic, prev))
			return
		}
		used[topic] = path
	}
	for _, name := range slices.Sorted(maps.Keys(c.Consumers)) {
		if name == DefaultConsumer {
			continue
		}
		path := "queue.consumers." + name
		cc := c.Consumers[name]
		if !validConsumerName(name) {
			errs = append(errs, fmt.Errorf("%s: invalid consumer name, must match [a-z][a-z0-9_]* and be at most %d characters", path, maxConsumerName))
		}
		errs = append(errs, cc.validateFields(path, false)...)
		for i, r := range cc.Retry {
			rpath := fmt.Sprintf("%s.retry[%d]", path, i)
			if r.Delay <= 0 {
				errs = append(errs, fmt.Errorf("%s.delay: must be positive", rpath))
			}
			if r.Topic == "" {
				errs = append(errs, fmt.Errorf("%s.topic: required", rpath))
			} else {
				use(rpath+".topic", r.Topic)
			}
		}
		switch {
		case cc.DeadLetterTopic == nil:
			errs = append(errs, fmt.Errorf(`%s.dead_letter_topic: required, set "" to drop messages that still fail after all retries`, path))
		case *cc.DeadLetterTopic != "":
			use(path+".dead_letter_topic", *cc.DeadLetterTopic)
		}
	}
	return errs
}

// validateFields 校验六个可覆盖的字段，required 为 true 时（default）每一项都必须写。
func (cc ConsumerConfig) validateFields(path string, required bool) []error {
	var errs []error
	missing := func(key string) {
		if required {
			errs = append(errs, fmt.Errorf("%s.%s: required", path, key))
		}
	}
	if cc.Start == nil {
		missing("start")
	} else if *cc.Start != StartEarliest && *cc.Start != StartLatest {
		errs = append(errs, fmt.Errorf("%s.start: invalid start %q, must be earliest or latest", path, *cc.Start))
	}
	for _, f := range []struct {
		key      string
		d        *time.Duration
		positive bool // true 时必须大于 0，否则不能为负
	}{
		{"session_timeout", cc.SessionTimeout, true},
		{"handle_timeout", cc.HandleTimeout, true},
		{"backoff", cc.Backoff, false},
		{"commit_interval", cc.CommitInterval, false},
	} {
		switch {
		case f.d == nil:
			missing(f.key)
		case f.positive && *f.d <= 0:
			errs = append(errs, fmt.Errorf("%s.%s: must be positive", path, f.key))
		case *f.d < 0:
			errs = append(errs, fmt.Errorf("%s.%s: must not be negative", path, f.key))
		}
	}
	if cc.Attempts == nil {
		missing("attempts")
	} else if *cc.Attempts < 1 {
		errs = append(errs, fmt.Errorf("%s.attempts: must be at least 1", path))
	}
	return errs
}

// validConsumerName 报告 name 是否是合法的消费者名。
func validConsumerName(name string) bool {
	return nameRE.MatchString(name) && len(name) <= maxConsumerName && name != DefaultConsumer
}

// consumerSettings 是合并了默认值之后，一个消费者实际生效的配置。
type consumerSettings struct {
	start           Start
	sessionTimeout  time.Duration
	handleTimeout   time.Duration
	attempts        int
	backoff         time.Duration
	commitInterval  time.Duration
	retry           []RetryConfig
	deadLetterTopic string
}

// consumerSettings 返回消费者 name 实际生效的配置，调用前配置已经通过 Validate。
func (c Config) consumerSettings(name string) consumerSettings {
	def, cc := c.Consumers[DefaultConsumer], c.Consumers[name]
	s := consumerSettings{
		start:          pick(cc.Start, def.Start),
		sessionTimeout: pick(cc.SessionTimeout, def.SessionTimeout),
		handleTimeout:  pick(cc.HandleTimeout, def.HandleTimeout),
		attempts:       pick(cc.Attempts, def.Attempts),
		backoff:        pick(cc.Backoff, def.Backoff),
		commitInterval: pick(cc.CommitInterval, def.CommitInterval),
		retry:          cc.Retry,
	}
	if cc.DeadLetterTopic != nil {
		s.deadLetterTopic = *cc.DeadLetterTopic
	}
	return s
}

// pick 返回 *v，v 为 nil 时返回 *def。
func pick[T any](v, def *T) T {
	if v != nil {
		return *v
	}
	return *def
}
