package mqueue

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/qq1060656096/drugox/mtenant"
)

// MaxMessageBytes 是一条消息的大小上限（1000 KiB）：key、内容和所有 header 的名字、值的字节数之和。
// 比 Kafka 默认的 1 MiB 略小，给进死信时加的 header 留出空间。更大的内容放到对象存储，消息里放地址。
const MaxMessageBytes = 1000 * 1024

// MaxErrorBytes 是死信上 HeaderError 的最大字节数，超出的部分截掉。
const MaxErrorBytes = 1024

// mqueue 自己使用的 header。HeaderTenant 随每条消息发送，其余的是进死信时加的，都以 HeaderPrefix 开头。
// 业务发送的消息不可以使用它们（见 ErrReservedHeader），处理函数收到的 TopicMessage.Headers 里也没有它们：
// 它们的内容已经填进 TopicMessage 的字段，租户 ID 放回 ctx。
// 第一版定下后不再修改，死信的查看、重新处理都依赖它们。
const (
	// HeaderPrefix 是 mqueue 自己使用的 header 的前缀。
	HeaderPrefix = "mqueue."
	// HeaderTopic 是消息最初发送到的 topic。
	HeaderTopic = HeaderPrefix + "topic"
	// HeaderPartition 是消息最初所在的分区，十进制。
	HeaderPartition = HeaderPrefix + "partition"
	// HeaderOffset 是消息最初在分区里的位置，十进制。
	HeaderOffset = HeaderPrefix + "offset"
	// HeaderTime 是消息最初写入的时间，RFC 3339 格式，带纳秒。
	HeaderTime = HeaderPrefix + "time"
	// HeaderGroupID 是处理失败的消费组。
	HeaderGroupID = HeaderPrefix + "group_id"
	// HeaderAttempts 是进死信之前一共处理了几次，十进制。处理函数返回 Permanent 时可能比配置的 attempts 小。
	HeaderAttempts = HeaderPrefix + "attempts"
	// HeaderError 是最后一次处理的错误信息，最多 MaxErrorBytes 字节。
	HeaderError = HeaderPrefix + "error"
	// HeaderTenant 是发送时 ctx 里的租户 ID，处理时放回 ctx。它是 mtenant.Key，和 HTTP 请求头、日志字段同名。
	HeaderTenant = mtenant.Key
)

// reservedHeader 判断 key 是不是 mqueue 自己使用的 header：以 HeaderPrefix 开头，或者是 HeaderTenant。
func reservedHeader(key string) bool {
	return key == HeaderTenant || strings.HasPrefix(key, HeaderPrefix)
}

// Message 是生产者发送的一条消息。发到哪个 topic 在发送时给，不在消息里。
type Message struct {
	// Key 决定消息进哪个分区：同一个 key 的消息进同一个分区，按发送的顺序处理。
	// 空字符串表示没有 key，消息由后端分散到各个分区。
	Key string
	// Value 是消息内容，编码由调用方决定，如 JSON。
	Value []byte
	// Headers 是附加的 header。名字不可以以 HeaderPrefix 开头，也不可以是 HeaderTenant。
	Headers map[string]string
}

// TopicMessage 是消费者交给处理函数的一条消息：一条 Message，加上它在哪个 topic、哪个分区、什么位置、
// 什么时间写入，以及这是第几次处理。queue dead-letter replay 交给处理函数的死信，这几项仍然是原消息的，
// 不是死信 topic 上的，所以 Topic、Partition、Offset 可以一起当作去重的 ID。
type TopicMessage struct {
	Message
	// Topic 是消息所在的 topic。订阅多个 topic 的消费组用它区分。
	Topic string
	// Partition 是消息所在的分区。
	Partition int
	// Offset 是消息在分区里的位置：同一个分区里后写入的更大，不保证连着。
	Offset int64
	// Time 是消息写入的时间。Kafka 只保存到毫秒。
	Time time.Time
	// Attempt 是这是第几次处理这条消息，从 1 起。进程重启后从 1 重新数；
	// 重新处理死信时是死信上记的处理次数加 1。
	Attempt int
}

// messageSize 返回 key、内容和所有 header 的名字、值的字节数之和。
func messageSize(key string, value []byte, headers []Header) int {
	n := len(key) + len(value)
	for _, h := range headers {
		n += len(h.Key) + len(h.Value)
	}
	return n
}

// encodeHeaders 把业务 header 按名字排序转成记录的 header，tenant 不为空时加上 HeaderTenant。
func encodeHeaders(headers map[string]string, tenant string) []Header {
	hs := make([]Header, 0, len(headers)+1)
	for _, k := range slices.Sorted(maps.Keys(headers)) {
		hs = append(hs, Header{Key: k, Value: []byte(headers[k])})
	}
	if tenant != "" {
		hs = append(hs, Header{Key: HeaderTenant, Value: []byte(tenant)})
	}
	return hs
}

// origin 是从记录里解出的、mqueue 自己的 header 里的信息。
type origin struct {
	tenant string // 租户 ID，没有时为空

	// 下面几项只有死信上有：记录带着 HeaderTopic 时 dead 为 true。
	dead      bool
	topic     string    // 消息最初发送到的 topic
	partition int       // 消息最初所在的分区
	offset    int64     // 消息最初在分区里的位置
	time      time.Time // 消息最初写入的时间
	groupID   string    // 处理失败的消费组
	attempts  int       // 进死信之前处理的次数
	cause     string    // 最后一次处理的错误信息
}

// decodeRecord 把读到的记录转成交给处理函数的消息：Topic、Partition、Offset、Time 是记录本身的，
// Headers 里没有 mqueue 自己的 header，Attempt 为 0，由调用方填写。mqueue 自己的 header 里的信息在 origin 里。
// 名字相同的 header 取后面的一个。
func decodeRecord(r Record) (TopicMessage, origin) {
	msg := TopicMessage{
		Message:   Message{Key: r.Key, Value: r.Value},
		Topic:     r.Topic,
		Partition: r.Partition,
		Offset:    r.Offset,
		Time:      r.Time,
	}
	var o origin
	internal := make(map[string]string)
	for _, h := range r.Headers {
		if reservedHeader(h.Key) {
			internal[h.Key] = string(h.Value)
			continue
		}
		if msg.Headers == nil {
			msg.Headers = make(map[string]string)
		}
		msg.Headers[h.Key] = string(h.Value)
	}
	o.tenant = internal[HeaderTenant]
	if topic, ok := internal[HeaderTopic]; ok {
		o.dead = true
		o.topic = topic
		o.partition, _ = strconv.Atoi(internal[HeaderPartition])
		o.offset, _ = strconv.ParseInt(internal[HeaderOffset], 10, 64)
		o.time, _ = time.Parse(time.RFC3339Nano, internal[HeaderTime])
		o.groupID = internal[HeaderGroupID]
		o.attempts, _ = strconv.Atoi(internal[HeaderAttempts])
		o.cause = internal[HeaderError]
	}
	return msg, o
}

// original 返回死信 msg 的原消息：Topic、Partition、Offset、Time 换成 o 里原消息的。o 不是死信时原样返回。
func (o origin) original(msg TopicMessage) TopicMessage {
	if !o.dead {
		return msg
	}
	msg.Topic, msg.Partition, msg.Offset, msg.Time = o.topic, o.partition, o.offset, o.time
	return msg
}

// deadLetterHeaders 返回把 msg 写进死信 topic 时的 header：msg 的业务 header，加上原消息的 topic、分区、位置、时间，
// 处理失败的消费组、处理的次数和最后一次的错误信息，有租户时带上租户。
func deadLetterHeaders(msg TopicMessage, tenant, groupID string, attempts int, cause error) []Header {
	hs := encodeHeaders(msg.Headers, "")
	add := func(k, v string) { hs = append(hs, Header{Key: k, Value: []byte(v)}) }
	add(HeaderTopic, msg.Topic)
	add(HeaderPartition, strconv.Itoa(msg.Partition))
	add(HeaderOffset, strconv.FormatInt(msg.Offset, 10))
	add(HeaderTime, msg.Time.Format(time.RFC3339Nano))
	add(HeaderGroupID, groupID)
	add(HeaderAttempts, strconv.Itoa(attempts))
	if cause != nil {
		add(HeaderError, truncateUTF8(cause.Error(), MaxErrorBytes))
	}
	if tenant != "" {
		add(HeaderTenant, tenant)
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
