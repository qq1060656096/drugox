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

	"github.com/qq1060656096/drugox/internal/decodehook"
	"github.com/qq1060656096/drugox/mdb"
)

// ErrUnsupported 表示后端不支持这个操作，如 Kafka 连接上没有 SQL 可以打印。
var ErrUnsupported = errors.New("mqueue: not supported by the driver")

// OffsetReset 是消费组在一个分区上还没有提交过位置时从哪里开始读，取值和 Kafka 的 auto.offset.reset 一样。
type OffsetReset string

const (
	// OffsetEarliest 从分区里还保留着的最早一条开始读。
	OffsetEarliest OffsetReset = "earliest"
	// OffsetLatest 只读之后写入的消息。
	OffsetLatest OffsetReset = "latest"
)

const (
	// RetentionUnknown 是 TopicStatus.Retention 的特殊值：读不到后端里实际的保留时间（如 Kafka 的账号没有权限），不算和配置不一致。
	RetentionUnknown time.Duration = -1
	// RetentionByConfig 是 TopicStatus.Retention 的特殊值：后端不单独保存保留时间，直接按配置执行（数据库后端）。
	RetentionByConfig time.Duration = -2
)

// Header 是记录的一个 header。
type Header struct {
	// Key 是 header 名。
	Key string
	// Value 是 header 的值。
	Value []byte
}

// Record 是驱动读写的一条记录，对应 Kafka 的一条 record。
type Record struct {
	// Topic 是 topic 名。
	Topic string
	// Partition 是分区号，从 0 开始。写入时由驱动按 key 定（见 KeyPartition），写入成功后填好。
	Partition int
	// Offset 是记录在分区里的位置，由驱动填写：读出时，以及写入成功后。同一个分区里后写入的更大，不要求连续。
	Offset int64
	// Key 是消息的 key，空字符串表示没有 key。
	Key string
	// Value 是消息内容。
	Value []byte
	// Headers 是记录的 header，按写入的顺序保存。
	Headers []Header
	// Time 是记录写入的时间，由驱动填写：读出时，以及写入成功后。
	Time time.Time
}

// TopicSpec 是配置里声明的一个 topic，也是应用对它的要求。
type TopicSpec struct {
	// Name 是 topic 名，就是后端里的名字。
	Name string
	// Partitions 是分区数。
	Partitions int
	// Retention 是保留时间，0 表示永久保留。
	Retention time.Duration
}

// TopicStatus 是一个 topic 在后端里的实际情况。
type TopicStatus struct {
	// Name 是 topic 名。
	Name string
	// Exists 报告 topic 在后端里是否存在。
	Exists bool
	// Partitions 是实际的分区数，不存在时为 0。
	Partitions int
	// Retention 是实际的保留时间，0 表示永久保留；RetentionUnknown、RetentionByConfig 见它们的说明。
	Retention time.Duration
}

// ProducerSpec 是配置里的一个生产者。
type ProducerSpec struct {
	// Name 是生产者名。
	Name string
	// DeliveryTimeout 是一次发送最多等多久。
	DeliveryTimeout time.Duration
	// Options 是后端自己的参数，如 Kafka 的 acks，已经由 Driver.ValidateProducer 校验过。
	Options map[string]any
}

// PartitionLag 是一个消费组在一个分区上的位置和积压。
type PartitionLag struct {
	// Topic 是 topic 名。
	Topic string
	// Partition 是分区号。
	Partition int
	// Committed 是已提交的位置：下一条要读的 offset，和 Kafka 一样。没有提交过时为 -1。
	Committed int64
	// Lag 是还没处理的记录条数：没有提交过时从还保留着的最早一条算起。
	Lag int64
}

// ConsumeOptions 是 Conn.Consume 的参数。
type ConsumeOptions struct {
	// GroupID 是消费组 ID。
	GroupID string
	// Topics 是订阅的 topic，至少一个。
	Topics []string
	// AutoOffsetReset 是还没有提交过位置的分区从哪里开始读。
	AutoOffsetReset OffsetReset
	// SessionTimeout 是成员多久没有心跳就算挂了，它的分区要交给别的成员。
	SessionTimeout time.Duration
	// RebalanceTimeout 是分区重新分配时等一个成员交出分区的最长时间，不短于 handle_timeout。
	RebalanceTimeout time.Duration
}

// Claim 是消费组分到的一个分区。一个分区同一时间只能被一个 Claim 持有。
type Claim interface {
	// Topic 返回 topic 名。
	Topic() string
	// Partition 返回分区号。
	Partition() int
	// Next 按 offset 的顺序返回下一条记录。没有新记录时阻塞；ctx 已结束时返回 ctx.Err()，不取出已缓冲的记录。
	// 调用方不调用 Next 时（如正在原地重试），驱动不应无限缓存这个分区的记录。
	Next(ctx context.Context) (Record, error)
	// Commit 提交位置 next：next 之前的记录都处理完了，下次分到这个分区时从 next 开始读，和 Kafka 提交的 offset 含义一样。
	// 按顺序提交。分区已经不归这个成员时返回错误。
	Commit(ctx context.Context, next int64) error
}

// ClaimFunc 处理分到的一个分区：循环调用 c.Next 处理记录，ctx 结束（分区被收回或停止消费）时返回。
// 返回非 nil 的错误表示出了无法继续的错误。
type ClaimFunc func(ctx context.Context, c Claim) error

// Conn 是驱动对一个连接的实现，必须可以并发使用。除了 Close，每个方法都可能连后端；Driver.Open 不连。
type Conn interface {
	// Send 按配置里名为 producer 的生产者的参数写入 records，它们的 Topic 相同。分区由驱动按 key 定：
	// 有 key 的用 KeyPartition 对后端里实际的分区数取模，没有 key 的分散到各个分区。全部持久化后把每条记录的
	// Partition、Offset、Time 填好，返回 nil；返回错误时可能已经写入了一部分。topic 在后端里不存在时返回包装
	// ErrTopicNotFound 的错误，一条都不写，也不把它建出来。
	Send(ctx context.Context, producer string, records []Record) error
	// SendDeadLetter 同 Send，但不经过配置里的生产者：固定等所有同步副本确认，不要求后端支持幂等写入。写死信时用。
	SendDeadLetter(ctx context.Context, records []Record) error
	// Consume 以消费组 opts.GroupID 的一个成员订阅 opts.Topics，一直阻塞到 ctx 结束或出错。
	// 每分到一个分区就在新的 goroutine 里调用一次 fn，分区被收回或 ctx 结束时取消 fn 收到的 ctx，
	// 等 fn 返回后才把分区交给别人；返回前主动离开消费组。fn 返回错误时停止消费，等所有 fn 返回后返回这个错误；
	// ctx 结束时等所有 fn 返回后返回 nil。后端暂时不通时一直重连，不返回；后端明确拒绝、再试也没用时返回错误。
	Consume(ctx context.Context, opts ConsumeOptions, fn ClaimFunc) error
	// Topics 返回 names 里每个 topic 的实际情况，顺序和 names 一致。
	Topics(ctx context.Context, names []string) ([]TopicStatus, error)
	// CreateTopic 按 spec 建 topic。已经存在时什么都不做，返回 false，哪怕分区数、保留时间和 spec 不一样。
	CreateTopic(ctx context.Context, spec TopicSpec) (created bool, err error)
	// InitOffsets 给消费组 group 在 topics 的每个分区上定下起始位置：reset 是 OffsetEarliest 时是还保留着的最早一条，
	// OffsetLatest 时是这一刻的末尾。已经有位置的分区不动，返回这次定下位置的分区数。
	// 消费组有成员在运行时可以什么都不做、返回 0：那些分区由运行中的成员按 AutoOffsetReset 定（Kafka 不接受组外提交）。
	InitOffsets(ctx context.Context, group string, topics []string, reset OffsetReset) (int, error)
	// Lag 返回消费组 group 在 topics 各分区上的位置和积压，按 topic、分区排序。
	Lag(ctx context.Context, group string, topics []string) ([]PartitionLag, error)
	// Read 不加入消费组，按 offset 的顺序读 topic 的分区 partition 里从 from（含）开始的最多 limit 条记录，limit 大于 0。
	// from 之前的记录已经按保留时间删掉时，从还保留着的最早一条开始。不等待新记录：读到末尾就返回，
	// 可能少于 limit 条或者一条也没有。分区不存在时返回错误。查看、处理死信时用。
	Read(ctx context.Context, topic string, partition int, from int64, limit int) ([]Record, error)
	// CommitOffset 不加入消费组，把消费组 group 在 topic 的分区 partition 上提交的位置设为 next，含义同 Claim.Commit。
	// 只用于没有成员在运行的消费组，即死信消费组。
	CommitOffset(ctx context.Context, group, topic string, partition int, next int64) error
	// Close 释放驱动自己创建的资源，不关闭从 Env 取到的共享资源。
	Close() error
}

// SQLPrinter 由用 SQL 建 topic、消费组的驱动实现（数据库后端），queue topic create、queue consumer create 的
// --dry-run 用它打印要执行的 SQL，交给 DBA 执行。返回的 SQL 不连后端就能生成，可以重复执行。
type SQLPrinter interface {
	// CreateTopicSQL 返回建 spec 这个 topic 的 SQL，已经存在时这些 SQL 什么都不改。
	CreateTopicSQL(spec TopicSpec) ([]string, error)
	// InitOffsetsSQL 返回给消费组 group 在 topics 的每个分区上定下起始位置的 SQL。位置在执行的那一刻才算，
	// 已经有位置的分区不动。
	InitOffsetsSQL(group string, topics []string, reset OffsetReset) ([]string, error)
}

// Env 是驱动创建 Conn 时可以使用的共享资源，由 app 传入。
type Env struct {
	// DB 按分组名和连接名返回数据库连接（mdb.Manager.Conn），数据库后端使用；没有配置数据库时为 nil。
	DB func(group, name string) (*mdb.Connection, error)
}

// DriverConfig 是驱动创建 Conn 时拿到的配置和共享资源，配置都已经通过校验。
type DriverConfig struct {
	// Name 是连接名。
	Name string
	// Options 是 connection 块里 driver 之外的项，用 DecodeOptions 解码。
	Options map[string]any
	// Topics 是声明在这个连接上的 topic，按配置的顺序。
	Topics []TopicSpec
	// Producers 是这个连接上的生产者，按配置的顺序。
	Producers []ProducerSpec
	// Env 是共享资源。
	Env Env
	// Logger 是记日志用的 logger，不为 nil，已经带着 connection 字段。
	Logger *slog.Logger
}

// Driver 是一种后端。Validate 开头的方法在校验配置时调用，不连后端；它们返回的错误可以是 errors.Join 合起来的多条，
// 不带包名和配置路径，Config.Validate 会加上。
type Driver interface {
	// ValidateConnection 校验 connection 块里 driver 之外的项。每条错误以项名开头，如 bootstrap_servers: required。
	ValidateConnection(options map[string]any) error
	// ValidateProducer 校验一个生产者里 name、delivery_timeout 之外的项。每条错误以项名开头，如 acks: required。
	ValidateProducer(options map[string]any) error
	// ValidateTopic 校验 topic 名是否符合后端的限制，错误只说明违反了哪一条。
	ValidateTopic(name string) error
	// ValidateGroup 校验消费组 ID（包括死信消费组）是否符合后端的限制，错误只说明违反了哪一条。
	ValidateGroup(id string) error
	// Open 创建 Conn，不连后端。返回的错误不需要带包名和连接名，New 会加上。
	Open(cfg DriverConfig) (Conn, error)
}

var (
	driversMu sync.RWMutex
	drivers   = make(map[string]Driver)
)

// Register 以 name 注册驱动，通常在驱动包的 init() 里调用。
// 名字重复或 d 为 nil 时 panic，同 database/sql.Register。
func Register(name string, d Driver) {
	driversMu.Lock()
	defer driversMu.Unlock()
	if d == nil {
		panic("mqueue: Register driver is nil")
	}
	if _, dup := drivers[name]; dup {
		panic("mqueue: Register called twice for driver " + name)
	}
	drivers[name] = d
}

// Drivers 返回排好序的已注册驱动名。
func Drivers() []string {
	driversMu.RLock()
	defer driversMu.RUnlock()
	return slices.Sorted(maps.Keys(drivers))
}

// lookupDriver 按名字查找驱动。
func lookupDriver(name string) (Driver, bool) {
	driversMu.RLock()
	defer driversMu.RUnlock()
	d, ok := drivers[name]
	return d, ok
}

// UnknownOptionError 表示配置里有驱动不认识的项，DecodeOptions 返回它。
// Config.Validate 把它写成 <配置路径>.<Key>: not supported by driver <驱动名>。
type UnknownOptionError struct {
	// Key 是不认识的项名。
	Key string
}

// Error 实现 error。
func (e *UnknownOptionError) Error() string {
	return e.Key + ": not supported by the driver"
}

// DecodeOptions 把驱动自己的参数解码到 out（结构体指针），给 Driver 的各个方法使用。
// 字符串会自动转换成目标类型（配置里 ${VAR} 展开后都是字符串），time.Duration 字段写成 "30s" 这样，没写单位的非 0 数字报错。
// 参数里没有的字段保持原值：必填的项用指针字段，解码后还是 nil 就是没写。
// 值不对的项每个返回一条以项名开头的错误，不认识的项每个返回一条 *UnknownOptionError，用 errors.Join 合在一起。
func DecodeOptions(options map[string]any, out any) error {
	var md mapstructure.Metadata
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook:       decodehook.Duration(),
		WeaklyTypedInput: true,
		Metadata:         &md,
		Result:           out,
	})
	if err != nil {
		return err
	}
	var errs []error
	if err := d.Decode(options); err != nil {
		errs = append(errs, decodeErrors(err)...)
	}
	slices.Sort(md.Unused)
	for _, key := range md.Unused {
		errs = append(errs, &UnknownOptionError{Key: key})
	}
	return errors.Join(errs...)
}

// decodeErrors 把 mapstructure 的解码错误拆成一条一条的，每条以项名开头。
func decodeErrors(err error) []error {
	var joined interface{ Unwrap() []error } // 几项都不对时，Decode 返回的错误里包着 errors.Join 合起来的错误
	if errors.As(err, &joined) {
		err = errors.Join(joined.Unwrap()...)
	}
	errs := flatten(err)
	for i, e := range errs {
		var de *mapstructure.DecodeError
		if errors.As(e, &de) {
			errs[i] = fmt.Errorf("%s: %w", de.Name(), de.Unwrap())
		}
	}
	return errs
}
