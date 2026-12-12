package mqueue

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"gorm.io/gorm"
)

// ErrUnsupported 表示驱动不支持这个操作，如 Kafka 驱动不负责建 topic。
var ErrUnsupported = errors.New("mqueue: not supported by the driver")

// Start 是新消费组（还没有提交过位置）开始读的位置。
type Start string

const (
	// StartEarliest 从分区里还保留着的最早一条开始读，对应 Kafka 的 auto.offset.reset=earliest。
	StartEarliest Start = "earliest"
	// StartLatest 只读分到分区之后新写入的消息，对应 Kafka 的 auto.offset.reset=latest。
	StartLatest Start = "latest"
)

// Record 是驱动读写的一条记录，对应 Kafka 的一条 record。
type Record struct {
	// Topic 是 topic 名。
	Topic string
	// Partition 是分区号，从 0 开始。写入时已经由 mqueue 算好，驱动按它写入。
	Partition int
	// Position 是记录在分区里的位置，由驱动填写：读出时，以及 Publish 写入成功后，交给 Publish 时为空。
	// 同一个分区里后写入的记录位置更大，但不要求连续；mqueue 用它提交、记录日志和返回给发送方。
	Position string
	// Key 是消息的 key，空字符串表示没有 key。
	Key string
	// Value 是消息内容。
	Value []byte
	// Headers 是消息的 header，按写入的顺序保存，key 可以重复。
	Headers []Header
	// Time 是记录的时间戳，驱动原样保存、原样读出（Kafka 精确到毫秒）。
	Time time.Time
}

// TopicSpec 是配置里声明的一个 topic。
type TopicSpec struct {
	// Name 是 topic 名，也是后端里的实际名字。
	Name string
	// Partitions 是分区数。
	Partitions int
	// Retention 是保留时间，0 表示永久保留。由驱动自己清理旧消息时使用；
	// Kafka 驱动不使用，保留时间由运维建 topic 时设置。
	Retention time.Duration
}

// TopicStatus 是一个 topic 在后端里的实际情况。
type TopicStatus struct {
	// Name 是 topic 名。
	Name string
	// Exists 报告 topic 是否存在。
	Exists bool
	// Partitions 是实际的分区数，不存在时为 0。
	Partitions int
}

// PartitionLag 是一个消费组在一个分区上的积压。
type PartitionLag struct {
	// Topic 是 topic 名。
	Topic string
	// Partition 是分区号。
	Partition int
	// Committed 是已提交的位置，没有提交过时为空。
	Committed string
	// Lag 是已提交的位置之后还没处理的记录条数。
	Lag int64
}

// ConsumeOptions 是 Conn.Consume 的参数。
type ConsumeOptions struct {
	// Group 是消费组 ID，即消费者名。
	Group string
	// Topics 是订阅的 topic，至少一个，都在这个连接上。
	Topics []string
	// Start 是新消费组开始读的位置。
	Start Start
	// SessionTimeout 是实例多久没有心跳就算挂了，它的分区要交给别的实例。
	SessionTimeout time.Duration
}

// Claim 是消费组分到的一个分区。一个分区同一时间只能被一个 Claim 持有。
type Claim interface {
	// Topic 返回 topic 名。
	Topic() string
	// Partition 返回分区号。
	Partition() int
	// Next 按位置顺序返回下一条记录。没有新记录时阻塞；ctx 已结束时返回 ctx.Err()，不取出已缓冲的记录。
	// 调用方不调用 Next 时（如等待重试的延迟），驱动不应无限缓存这个分区的记录。
	Next(ctx context.Context) (Record, error)
	// Commit 提交到 position（含）为止，表示这条记录和它之前的记录都处理完了，
	// 下次分到这个分区时从 position 之后开始读。position 是 Next 返回过的位置，按顺序提交。
	Commit(ctx context.Context, position string) error
}

// ClaimFunc 处理分到的一个分区：循环调用 c.Next 处理记录，ctx 结束（分区被收回或停止消费）时返回。
// 返回非 nil 的错误表示出了无法继续的错误。
type ClaimFunc func(ctx context.Context, c Claim) error

// Conn 是驱动对一个连接的实现，必须可以并发使用。
type Conn interface {
	// Publish 写入 records，每条的 Topic、Partition 都已经设好，Position 为空。
	// 全部持久化后把每条记录的 Position 填好（和读出时的值一样），返回 nil；返回错误时可能已经写入了一部分。
	Publish(ctx context.Context, records []Record) error
	// Consume 以消费组 opts.Group 订阅 opts.Topics，一直阻塞到 ctx 结束或出错。
	// 每分到一个分区就在新的 goroutine 里调用一次 fn，分区被收回或 ctx 结束时取消 fn 收到的 ctx，
	// 等 fn 返回后才把分区交给别人。fn 返回错误时停止消费，等所有 fn 返回后返回这个错误；
	// ctx 结束时等所有 fn 返回后返回 nil。
	Consume(ctx context.Context, opts ConsumeOptions, fn ClaimFunc) error
	// Topics 返回 names 里每个 topic 的实际情况，顺序和 names 一致。
	Topics(ctx context.Context, names []string) ([]TopicStatus, error)
	// CreateTopics 建出 specs 里还不存在的 topic，已经存在的跳过，可以重复调用。
	// 驱动不负责建 topic 时返回 ErrUnsupported。
	CreateTopics(ctx context.Context, specs []TopicSpec) error
	// Lag 返回消费组 group 在 topics 各分区上的积压，按 topic、分区排序。
	Lag(ctx context.Context, group string, topics []string) ([]PartitionLag, error)
	// Read 不加入消费组，按位置顺序读 topic 的分区 partition 里从 from（含）开始的最多 limit 条记录，limit 大于 0。
	// from 为空，或者 from 之前的记录已经按保留时间删掉时，从还保留着的最早一条开始。不等待新记录：
	// 读到末尾就返回，可能少于 limit 条或者一条也没有。查看、搬运死信时使用，对应 Kafka 不加入消费组的 assign、seek。
	Read(ctx context.Context, topic string, partition int, from string, limit int) ([]Record, error)
	// CommitOffset 不加入消费组，把消费组 group 在 topic 的分区 partition 上的提交位置设为 position（含），
	// 和 Claim.Commit 一样表示 position 和它之前的记录都处理完了，Lag 和以后的 Consume 从它之后算起。
	// 只用于没有成员在运行的消费组，如记录死信处理到哪里的游标（见 DeadLetterGroup）。
	CommitOffset(ctx context.Context, group, topic string, partition int, position string) error
	// Close 释放驱动自己创建的资源，不关闭从 Env 取到的共享资源。
	Close() error
}

// Env 是驱动创建 Conn 时可以使用的共享资源，由 app 传入。
type Env struct {
	// DB 按分组名和连接名返回数据库连接（mdb.Manager.Conn），数据库驱动使用；没有配置数据库时为 nil。
	DB func(group, name string) (*gorm.DB, error)
}

// DriverConfig 是驱动创建 Conn 时拿到的配置和共享资源。
type DriverConfig struct {
	// Name 是连接名。
	Name string
	// Options 是连接配置里 driver 之外的 key，没有时为 nil，用 DecodeOptions 解码。
	Options map[string]any
	// Topics 是声明在这个连接上的 topic，按名字排序。
	Topics []TopicSpec
	// Env 是共享资源。
	Env Env
	// Logger 是记日志用的 logger，不为 nil。
	Logger *slog.Logger
}

// Factory 根据连接配置创建 Conn。返回的错误不需要带包名和连接名，New 会统一加上。
type Factory func(cfg DriverConfig) (Conn, error)

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Factory)
)

// Register 以 name 注册驱动，通常在驱动包的 init() 里调用。
// 名字重复或 f 为 nil 时 panic，同 database/sql.Register。
func Register(name string, f Factory) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if f == nil {
		panic("mqueue: Register factory is nil")
	}
	if _, dup := drivers[name]; dup {
		panic("mqueue: Register called twice for driver " + name)
	}
	drivers[name] = f
}

// Drivers 返回排好序的已注册驱动名。
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	return slices.Sorted(maps.Keys(drivers))
}

// lookupDriver 按名字查找驱动。
func lookupDriver(name string) (Factory, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	f, ok := drivers[name]
	return f, ok
}

// DecodeOptions 把连接的驱动参数解码到 out（结构体指针），给驱动的 Factory 使用。
// 未知参数报错；字符串会自动转换成目标类型（配置里 ${VAR} 展开后都是字符串），
// time.Duration 字段支持 "30s" 这样的写法。参数里没有的字段保持原值，可以先在 out 里填好默认值。
func DecodeOptions(options map[string]any, out any) error {
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook:       mapstructure.StringToTimeDurationHookFunc(),
		ErrorUnused:      true,
		WeaklyTypedInput: true,
		Result:           out,
	})
	if err != nil {
		return err
	}
	if err := d.Decode(options); err != nil {
		return fmt.Errorf("decode options: %w", err)
	}
	return nil
}
