package mqueue

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qq1060656096/drugox/mtenant"
)

// MaxMessageBytes 是一条消息的大小上限：key、value 和所有 header 的 key、value 的字节数之和。
// 比 Kafka 默认的 1MB 略小，给转到重试 topic、死信 topic 时加的 header 留出空间。
const MaxMessageBytes = 1000 * 1024

// mqueue 自己使用的 header：HeaderTenant 随每条消息发送，其余的是转到重试 topic、死信 topic 时加的。
// 除了 HeaderTenant 都以 mqueue. 开头；HeaderTenant 是 mtenant.Key，和 HTTP 请求头、日志字段同名。
// 业务发送的消息不能使用这些 header（见 reservedHeader），处理函数收到的 Message.Headers 里也不包含它们
// （它们的内容已经填进 Message 的字段，租户 ID 放回 ctx）。
// 第一版定下后不再修改，以后的死信查看、重新处理都依赖它们。
const (
	// HeaderPrefix 是 mqueue 自己使用的 header 前缀。
	HeaderPrefix = "mqueue."
	// HeaderTopic 是原消息的 topic。
	HeaderTopic = HeaderPrefix + "topic"
	// HeaderPartition 是原消息的分区号，十进制。
	HeaderPartition = HeaderPrefix + "partition"
	// HeaderPosition 是原消息的位置。
	HeaderPosition = HeaderPrefix + "position"
	// HeaderTime 是原消息的时间，RFC 3339 格式，带纳秒。
	HeaderTime = HeaderPrefix + "time"
	// HeaderAttempts 是到转走时为止一共处理了几次，十进制。
	HeaderAttempts = HeaderPrefix + "attempts"
	// HeaderConsumer 是转进死信的消费者名，只在死信里有。
	HeaderConsumer = HeaderPrefix + "consumer"
	// HeaderError 是最后一次处理的错误信息，最多 MaxErrorBytes 字节，只在死信里有。
	HeaderError = HeaderPrefix + "error"
	// HeaderTenant 是发送时 ctx 里的租户 ID，处理时放回 ctx。
	HeaderTenant = mtenant.Key
)

// reservedHeader 判断 key 是不是 mqueue 自己使用的 header：以 HeaderPrefix 开头，或者是 HeaderTenant。
func reservedHeader(key string) bool {
	return key == HeaderTenant || strings.HasPrefix(key, HeaderPrefix)
}

// MaxErrorBytes 是死信里 HeaderError 的最大字节数，超出的部分截掉。
const MaxErrorBytes = 1024

// Header 是消息的一个 header。
type Header struct {
	// Key 是 header 名。
	Key string
	// Value 是 header 的值。
	Value []byte
}

// Message 是一条消息。发送时填 Key、Value、Headers、Time；处理函数收到的消息还带着 Topic、Partition、Position、Attempt。
type Message struct {
	// Key 决定消息写到哪个分区：同一个 key 的消息写到同一个分区，按发送的顺序处理。
	// 为空表示没有 key，消息轮流写到各个分区。
	Key string
	// Value 是消息内容，编码由调用方决定，如 JSON。
	Value []byte
	// Headers 是附加的 header，key 可以重复，不能以 HeaderPrefix 开头，也不能是 HeaderTenant。
	Headers []Header
	// Time 是消息的时间，发送时为零值表示当前时间。Kafka 只保存到毫秒。
	Time time.Time

	// Topic 是消息最初发送到的 topic。从重试 topic 读到的消息也是最初的 topic。发送时忽略。
	Topic string
	// Partition 是消息最初所在的分区。发送时忽略。
	Partition int
	// Position 是消息最初在分区里的位置。发送时忽略。
	Position string
	// Attempt 是这是第几次处理这条消息，从 1 开始，转到重试 topic 后继续累加。发送时忽略。
	Attempt int
}

// Header 返回第一个名为 key 的 header 的值，没有时返回 false。
func (m Message) Header(key string) ([]byte, bool) {
	for _, h := range m.Headers {
		if h.Key == key {
			return h.Value, true
		}
	}
	return nil, false
}

// messageSize 返回 key、value 和所有 header 的字节数之和。
func messageSize(key string, value []byte, headers []Header) int {
	n := len(key) + len(value)
	for _, h := range headers {
		n += len(h.Key) + len(h.Value)
	}
	return n
}

// origin 是从记录里解出的、mqueue 自己的 header 里的信息。
type origin struct {
	attempts int    // 之前已经处理的次数
	tenant   string // 租户 ID，没有时为空
	cause    string // 死信里最后一次处理的错误信息，不是死信时为空
}

// decodeRecord 把读到的记录转成交给处理函数的消息。记录带着 HeaderTopic 时是转到重试 topic 的消息，
// Topic、Partition、Position、Time 取 header 里原消息的值；否则取记录本身的值。
// 返回的消息不包含 mqueue 自己的 header（见 reservedHeader），Attempt 为 0，由调用方填写。
func decodeRecord(r Record) (Message, origin) {
	msg := Message{Key: r.Key, Value: r.Value, Time: r.Time, Topic: r.Topic, Partition: r.Partition, Position: r.Position}
	var o origin
	internal := make(map[string]string)
	for _, h := range r.Headers {
		if reservedHeader(h.Key) {
			internal[h.Key] = string(h.Value)
			continue
		}
		msg.Headers = append(msg.Headers, h)
	}
	o.tenant = internal[HeaderTenant]
	o.cause = internal[HeaderError]
	if topic, ok := internal[HeaderTopic]; ok {
		msg.Topic = topic
		msg.Partition, _ = strconv.Atoi(internal[HeaderPartition])
		msg.Position = internal[HeaderPosition]
		if t, err := time.Parse(time.RFC3339Nano, internal[HeaderTime]); err == nil {
			msg.Time = t
		}
		o.attempts, _ = strconv.Atoi(internal[HeaderAttempts])
	}
	return msg, o
}

// forwardHeaders 返回把 msg 转到重试 topic 或死信 topic 时的 header：msg 的业务 header，
// 加上原消息的 topic、分区、位置、时间和已处理次数；consumer 不为空时（转进死信）再加上消费者名和错误信息。
func forwardHeaders(msg Message, o origin, attempts int, consumer string, cause error) []Header {
	hs := make([]Header, 0, len(msg.Headers)+8)
	hs = append(hs, msg.Headers...)
	add := func(k, v string) { hs = append(hs, Header{Key: k, Value: []byte(v)}) }
	add(HeaderTopic, msg.Topic)
	add(HeaderPartition, strconv.Itoa(msg.Partition))
	add(HeaderPosition, msg.Position)
	add(HeaderTime, msg.Time.Format(time.RFC3339Nano))
	add(HeaderAttempts, strconv.Itoa(attempts))
	if o.tenant != "" {
		add(HeaderTenant, o.tenant)
	}
	if consumer != "" {
		add(HeaderConsumer, consumer)
		if cause != nil {
			add(HeaderError, truncateUTF8(cause.Error(), MaxErrorBytes))
		}
	}
	return hs
}

// truncateUTF8 把 s 截到最多 n 个字节，不切断多字节字符。
func truncateUTF8(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) { // s[n] 是被截掉的第一个字节，它不是字符的开头说明切在了字符中间
		n--
	}
	return s[:n]
}
