package mqueue

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

// maxBackoff 是原地重试的最长间隔，也是 backoff 的上限。
const maxBackoff = time.Hour

// OnExhausted 是一条消息的处理次数用完之后怎么办。
type OnExhausted string

const (
	// ExhaustedDeadLetter 把消息写进消费组的死信 topic。
	ExhaustedDeadLetter OnExhausted = "dead_letter"
	// ExhaustedDrop 记一条 error 日志后丢弃消息。
	ExhaustedDrop OnExhausted = "drop"
)

// Config 是队列配置，对应配置文件的 queue 段：连接的列表。
//
// 每一项都必填，没有默认值；写错、多写、少写都由 Validate 报出。数值和时间用指针字段，nil 表示配置里没写。
type Config []ConnectionConfig

// ConnectionConfig 是一个连接：一个后端，以及这个连接上用到的 topic、生产者、消费组。
// topic、生产者、消费组属于所在的连接，只在同一个连接里互相引用。
type ConnectionConfig struct {
	// Name 是连接名，在 queue 段里唯一。代码、命令行、日志里用它指这个后端；按用途起名，换后端时不改。
	Name string `mapstructure:"name"`
	// Connection 是后端和它自己的参数。
	Connection BackendConfig `mapstructure:"connection"`
	// Topics 是这个连接上程序读写的所有 topic，死信 topic 也在这里。用不到时可以不写。
	Topics []TopicConfig `mapstructure:"topics"`
	// Producers 是这个连接上的生产者。用不到时可以不写。
	Producers []ProducerConfig `mapstructure:"producers"`
	// Consumers 是这个连接上的消费组。用不到时可以不写。
	Consumers []ConsumerConfig `mapstructure:"consumers"`
	// Unknown 收集不认识的项，有的话 Validate 报错。
	Unknown map[string]any `mapstructure:",remain"`
}

// BackendConfig 是连接的 connection 块。
type BackendConfig struct {
	// Driver 是后端：kafka 或 database。
	Driver string `mapstructure:"driver"`
	// Options 收集其余的项，是后端自己的参数，由驱动校验。
	Options map[string]any `mapstructure:",remain"`
}

// TopicConfig 是一个 topic 的声明。partitions、retention 是应用对它的要求：建 topic 时照它建，
// 和后端里的实际值不一样时不影响收发。
type TopicConfig struct {
	// Name 是 topic 名，就是后端里的名字，在连接里唯一。
	Name string `mapstructure:"name"`
	// Partitions 是分区数，至少为 1。
	Partitions *int `mapstructure:"partitions"`
	// Retention 是保留时间，不可以为负，0 表示永久保留。
	Retention *time.Duration `mapstructure:"retention"`
	// Unknown 收集不认识的项，有的话 Validate 报错。
	Unknown map[string]any `mapstructure:",remain"`
}

// ProducerConfig 是一个生产者：一组发送参数，不绑定 topic。
type ProducerConfig struct {
	// Name 是生产者名，在连接里唯一，代码里用它取生产者。
	Name string `mapstructure:"name"`
	// DeliveryTimeout 是一次发送最多等多久，大于 0。
	DeliveryTimeout *time.Duration `mapstructure:"delivery_timeout"`
	// Options 收集其余的项，是后端自己的参数（Kafka 的 acks、enable_idempotence、compression_type），由驱动校验。
	Options map[string]any `mapstructure:",remain"`
}

// ConsumerConfig 是一个消费组。
type ConsumerConfig struct {
	// GroupID 是消费组 ID，就是后端里消费组的名字，在连接里唯一。代码里注册消费者、命令行里都用它。
	GroupID string `mapstructure:"group_id"`
	// Topics 是订阅的 topic，至少一个，不重复，都在这个连接上声明过。
	Topics []string `mapstructure:"topics"`
	// AutoOffsetReset 是还没有提交过位置的分区从哪里开始读：earliest 或 latest。
	AutoOffsetReset string `mapstructure:"auto_offset_reset"`
	// SessionTimeout 是进程挂掉多久后它的分区交给别的进程，大于 0。
	SessionTimeout *time.Duration `mapstructure:"session_timeout"`
	// AutoCommitInterval 是多久提交一次处理到的位置，不可以为负，0 表示每条处理完立即提交。
	AutoCommitInterval *time.Duration `mapstructure:"auto_commit_interval"`
	// HandleTimeout 是处理一条消息的超时，大于 0。
	HandleTimeout *time.Duration `mapstructure:"handle_timeout"`
	// Attempts 是一条消息一共处理几次，至少为 1；1 表示不原地重试。
	Attempts *int `mapstructure:"attempts"`
	// Backoff 是两次处理之间等多久，每次翻倍，最长 1 小时；不可以为负，不可以超过 1 小时。
	Backoff *time.Duration `mapstructure:"backoff"`
	// OnExhausted 是次数用完之后怎么办：dead_letter 或 drop。
	OnExhausted string `mapstructure:"on_exhausted"`
	// DeadLetterTopic 是死信 topic：on_exhausted 是 dead_letter 时必填，是 drop 时不可以写。
	// 它在这个连接上声明过，只属于这个消费组。
	DeadLetterTopic string `mapstructure:"dead_letter_topic"`
	// DeadLetterGroupID 是死信消费组的名字，它在死信 topic 上提交的位置记录死信处理到哪里。填写的条件同 DeadLetterTopic。
	DeadLetterGroupID string `mapstructure:"dead_letter_group_id"`
	// Unknown 收集不认识的项，有的话 Validate 报错。
	Unknown map[string]any `mapstructure:",remain"`
}

// Validate 校验配置本身，不连后端。所有错误用 errors.Join 一次返回，每条错误指出是哪一项：有名字的用名字，
// 没有名字的用下标（从 0 起），如 queue[main].consumers[order.inventory].backoff: required、
// queue[main].topics[2].name: required。后端自己的参数和名字的限制由驱动校验，一起报出。
// 和代码里注册的消费者对照的校验见 Manager.CheckConsumers。
func (c Config) Validate() error {
	var errs []error
	seen := make(map[string]bool, len(c))
	for i, cc := range c {
		path := "queue[" + nameOrIndex(cc.Name, i) + "]"
		if err := checkName(cc.Name); err != nil {
			errs = append(errs, fmt.Errorf("%s.name: %w", path, err))
		} else if seen[cc.Name] {
			errs = append(errs, fmt.Errorf("%s.name: duplicate connection name %q", path, cc.Name))
		}
		seen[cc.Name] = true
		errs = append(errs, cc.validate(path)...)
	}
	return errors.Join(errs...)
}

// validate 校验一个连接，path 是它的配置路径。
func (cc ConnectionConfig) validate(path string) []error {
	errs := unknownKeys(path, cc.Unknown)

	var d Driver
	switch name := cc.Connection.Driver; {
	case name == "":
		errs = append(errs, fmt.Errorf("%s.connection.driver: required", path))
	default:
		var ok bool
		if d, ok = lookupDriver(name); !ok {
			errs = append(errs, fmt.Errorf("%s.connection.driver: %w %q, registered drivers: %s",
				path, ErrUnknownDriver, name, strings.Join(Drivers(), ", ")))
		}
	}
	if d != nil {
		errs = append(errs, driverErrors(path+".connection", cc.Connection.Driver, d.ValidateConnection(cc.Connection.Options))...)
	}

	declared := make(map[string]bool, len(cc.Topics))
	for i, tc := range cc.Topics {
		tpath := fmt.Sprintf("%s.topics[%s]", path, nameOrIndex(tc.Name, i))
		errs = append(errs, unknownKeys(tpath, tc.Unknown)...)
		switch err := checkName(tc.Name); {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s.name: %w", tpath, err))
		case declared[tc.Name]:
			errs = append(errs, fmt.Errorf("%s.name: duplicate topic name %q", tpath, tc.Name))
		case d != nil:
			if err := checkTopicName(cc.Connection.Driver, tc.Name); err != nil {
				errs = append(errs, fmt.Errorf("%s.name: %w", tpath, err))
			}
		}
		declared[tc.Name] = true
		switch {
		case tc.Partitions == nil:
			errs = append(errs, fmt.Errorf("%s.partitions: required", tpath))
		case *tc.Partitions < 1:
			errs = append(errs, fmt.Errorf("%s.partitions: must be at least 1", tpath))
		}
		switch {
		case tc.Retention == nil:
			errs = append(errs, fmt.Errorf("%s.retention: required, 0 means forever", tpath))
		case *tc.Retention < 0:
			errs = append(errs, fmt.Errorf("%s.retention: must not be negative, 0 means forever", tpath))
		}
	}

	producers := make(map[string]bool, len(cc.Producers))
	for i, pc := range cc.Producers {
		ppath := fmt.Sprintf("%s.producers[%s]", path, nameOrIndex(pc.Name, i))
		if err := checkName(pc.Name); err != nil {
			errs = append(errs, fmt.Errorf("%s.name: %w", ppath, err))
		} else if producers[pc.Name] {
			errs = append(errs, fmt.Errorf("%s.name: duplicate producer name %q", ppath, pc.Name))
		}
		producers[pc.Name] = true
		switch {
		case pc.DeliveryTimeout == nil:
			errs = append(errs, fmt.Errorf("%s.delivery_timeout: required", ppath))
		case *pc.DeliveryTimeout <= 0:
			errs = append(errs, fmt.Errorf("%s.delivery_timeout: must be positive", ppath))
		}
		if d != nil {
			errs = append(errs, driverErrors(ppath, cc.Connection.Driver, d.ValidateProducer(pc.Options))...)
		}
	}
	return append(errs, cc.validateConsumers(path, d, declared)...)
}

// validateConsumers 校验连接的消费组。declared 是这个连接上声明过的 topic，d 是连接的驱动，没有注册时为 nil。
func (cc ConnectionConfig) validateConsumers(path string, d Driver, declared map[string]bool) []error {
	var errs []error
	groups := make(map[string]bool, len(cc.Consumers)) // 所有 group_id
	deadTopics := make(map[string]string)              // 死信 topic → 第一个用它的消费组
	deadGroups := make(map[string]string)              // 死信消费组 → 第一个用它的消费组
	for _, c := range cc.Consumers {
		groups[c.GroupID] = true
		if c.DeadLetterTopic != "" {
			if _, ok := deadTopics[c.DeadLetterTopic]; !ok {
				deadTopics[c.DeadLetterTopic] = c.GroupID
			}
		}
		if c.DeadLetterGroupID != "" {
			if _, ok := deadGroups[c.DeadLetterGroupID]; !ok {
				deadGroups[c.DeadLetterGroupID] = c.GroupID
			}
		}
	}

	seen := make(map[string]bool, len(cc.Consumers))
	for i, c := range cc.Consumers {
		cpath := fmt.Sprintf("%s.consumers[%s]", path, nameOrIndex(c.GroupID, i))
		errs = append(errs, unknownKeys(cpath, c.Unknown)...)
		switch err := checkName(c.GroupID); {
		case err != nil:
			errs = append(errs, fmt.Errorf("%s.group_id: %w", cpath, err))
		case seen[c.GroupID]:
			errs = append(errs, fmt.Errorf("%s.group_id: duplicate group_id %q", cpath, c.GroupID))
		case d != nil:
			if err := d.ValidateGroup(c.GroupID); err != nil {
				errs = append(errs, fmt.Errorf("%s.group_id: %w", cpath, err))
			}
		}
		first := !seen[c.GroupID] // 重复的 group_id 只有第一个参与死信 topic、死信消费组的归属判断
		seen[c.GroupID] = true

		if len(c.Topics) == 0 {
			errs = append(errs, fmt.Errorf("%s.topics: required, at least one topic", cpath))
		}
		for j, t := range c.Topics {
			tpath := fmt.Sprintf("%s.topics[%d]", cpath, j)
			switch owner, dead := deadTopics[t]; {
			case t == "":
				errs = append(errs, fmt.Errorf("%s: must not be empty", tpath))
			case slices.Contains(c.Topics[:j], t):
				errs = append(errs, fmt.Errorf("%s: duplicate topic %q", tpath, t))
			case !declared[t]:
				errs = append(errs, fmt.Errorf("%s: topic %q is not declared in %s.topics", tpath, t, path))
			case dead:
				errs = append(errs, fmt.Errorf("%s: topic %q is the dead letter topic of consumer group %q, it cannot be subscribed to", tpath, t, owner))
			}
		}

		if c.AutoOffsetReset == "" {
			errs = append(errs, fmt.Errorf("%s.auto_offset_reset: required, earliest or latest", cpath))
		} else if r := OffsetReset(c.AutoOffsetReset); r != OffsetEarliest && r != OffsetLatest {
			errs = append(errs, fmt.Errorf("%s.auto_offset_reset: invalid value %q, must be earliest or latest", cpath, c.AutoOffsetReset))
		}
		for _, f := range []struct {
			key      string
			d        *time.Duration
			positive bool // true 时必须大于 0，否则不可以为负
		}{
			{"session_timeout", c.SessionTimeout, true},
			{"auto_commit_interval", c.AutoCommitInterval, false},
			{"handle_timeout", c.HandleTimeout, true},
			{"backoff", c.Backoff, false},
		} {
			switch {
			case f.d == nil:
				errs = append(errs, fmt.Errorf("%s.%s: required", cpath, f.key))
			case f.positive && *f.d <= 0:
				errs = append(errs, fmt.Errorf("%s.%s: must be positive", cpath, f.key))
			case *f.d < 0:
				errs = append(errs, fmt.Errorf("%s.%s: must not be negative", cpath, f.key))
			}
		}
		if c.Backoff != nil && *c.Backoff > maxBackoff {
			errs = append(errs, fmt.Errorf("%s.backoff: must not be more than %s", cpath, maxBackoff))
		}
		switch {
		case c.Attempts == nil:
			errs = append(errs, fmt.Errorf("%s.attempts: required", cpath))
		case *c.Attempts < 1:
			errs = append(errs, fmt.Errorf("%s.attempts: must be at least 1", cpath))
		}

		switch OnExhausted(c.OnExhausted) {
		case "":
			errs = append(errs, fmt.Errorf("%s.on_exhausted: required, dead_letter or drop", cpath))
		case ExhaustedDrop:
			if c.DeadLetterTopic != "" {
				errs = append(errs, fmt.Errorf("%s.dead_letter_topic: not allowed when on_exhausted is drop", cpath))
			}
			if c.DeadLetterGroupID != "" {
				errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: not allowed when on_exhausted is drop", cpath))
			}
		case ExhaustedDeadLetter:
			switch owner := deadTopics[c.DeadLetterTopic]; {
			case c.DeadLetterTopic == "":
				errs = append(errs, fmt.Errorf("%s.dead_letter_topic: required when on_exhausted is dead_letter", cpath))
			case !declared[c.DeadLetterTopic]:
				errs = append(errs, fmt.Errorf("%s.dead_letter_topic: topic %q is not declared in %s.topics", cpath, c.DeadLetterTopic, path))
			case owner != c.GroupID || !first:
				errs = append(errs, fmt.Errorf("%s.dead_letter_topic: topic %q is already the dead letter topic of consumer group %q", cpath, c.DeadLetterTopic, owner))
			}
			id := c.DeadLetterGroupID
			switch owner := deadGroups[id]; {
			case id == "":
				errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: required when on_exhausted is dead_letter", cpath))
			case checkName(id) != nil:
				errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: %w", cpath, checkName(id)))
			case groups[id]:
				errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: %q is also a group_id, the dead letter group must be a group of its own", cpath, id))
			case owner != c.GroupID || !first:
				errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: %q is already the dead letter group of consumer group %q", cpath, id, owner))
			case d != nil:
				if err := d.ValidateGroup(id); err != nil {
					errs = append(errs, fmt.Errorf("%s.dead_letter_group_id: %w", cpath, err))
				}
			}
		default:
			errs = append(errs, fmt.Errorf("%s.on_exhausted: invalid value %q, must be dead_letter or drop", cpath, c.OnExhausted))
		}
	}
	return errs
}

// nameOrIndex 返回配置路径里方括号中的内容：有名字的用名字，没有名字的用下标。
func nameOrIndex(name string, i int) string {
	if name == "" {
		return strconv.Itoa(i)
	}
	return name
}

// checkName 是 mqueue 自己对名字的检查：不可以为空，不可以有空白和控制字符（命令的表格按空白分列）。
// 其余的限制由后端决定，见 Driver.ValidateTopic、Driver.ValidateGroup。
func checkName(name string) error {
	if name == "" {
		return errors.New("required")
	}
	if strings.ContainsFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
		return fmt.Errorf("invalid name %q, must not contain whitespace or control characters", name)
	}
	return nil
}

// checkTopicName 校验 topic 名：不为空、没有空白和控制字符，再由驱动 driver 校验后端的限制；驱动没有注册时只做前一项。
func checkTopicName(driver, name string) error {
	if err := checkName(name); err != nil {
		return err
	}
	if d, ok := lookupDriver(driver); ok {
		return d.ValidateTopic(name)
	}
	return nil
}

// unknownKeys 给 unknown 里每个不认识的项返回一条错误。
func unknownKeys(path string, unknown map[string]any) []error {
	var errs []error
	for _, key := range slices.Sorted(maps.Keys(unknown)) {
		errs = append(errs, fmt.Errorf("%s.%s: unknown key", path, key))
	}
	return errs
}

// driverErrors 把驱动返回的错误（可能是 errors.Join 合起来的多条）拆开，每条前面加上配置路径 path。
func driverErrors(path, driver string, err error) []error {
	var errs []error
	for _, e := range flatten(err) {
		var unknown *UnknownOptionError
		if errors.As(e, &unknown) {
			errs = append(errs, fmt.Errorf("%s.%s: not supported by driver %s", path, unknown.Key, driver))
			continue
		}
		errs = append(errs, fmt.Errorf("%s.%w", path, e))
	}
	return errs
}

// flatten 把 errors.Join 合起来的错误拆成一条一条的，nil 返回空。
func flatten(err error) []error {
	if err == nil {
		return nil
	}
	if joined, ok := err.(interface{ Unwrap() []error }); ok {
		var out []error
		for _, e := range joined.Unwrap() {
			out = append(out, flatten(e)...)
		}
		return out
	}
	return []error{err}
}
