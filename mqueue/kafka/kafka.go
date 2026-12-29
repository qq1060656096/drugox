package kafka

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl"
	"github.com/twmb/franz-go/pkg/sasl/plain"
	"github.com/twmb/franz-go/pkg/sasl/scram"

	"github.com/qq1060656096/drugox/mqueue"
)

// Name 是本驱动注册的名字，也是配置里 connection.driver 的取值。
const Name = "kafka"

// maxTopicNameLength 是 Kafka 对 topic 名长度的限制。
const maxTopicNameLength = 249

// maxBatchBytes 是一个批次的大小上限（1 MiB），略小于 broker 的 message.max.bytes 的默认值（1048588）。
// 比 mqueue.MaxMessageBytes 大，一条最大的消息加上进死信时的 header 放得下；franz-go 默认的上限（1000012）放不下。
const maxBatchBytes = 1 << 20

// maxLargeBatchBytes 是写超过 mqueue.MaxMessageBytes 的死信时一个批次的大小上限（100 MiB），和 broker 的
// socket.request.max.bytes 的默认值一样大。实际能不能写进去由死信 topic 的 max.message.bytes 决定。
const maxLargeBatchBytes = 100 << 20

// security_protocol 的取值，同 Kafka 的 security.protocol。
const (
	protocolPlaintext     = "PLAINTEXT"
	protocolSSL           = "SSL"
	protocolSASLPlaintext = "SASL_PLAINTEXT"
	protocolSASLSSL       = "SASL_SSL"
)

// sasl_mechanism 的取值，同 Kafka 的 sasl.mechanism。
const (
	mechanismPlain       = "PLAIN"
	mechanismScramSHA256 = "SCRAM-SHA-256"
	mechanismScramSHA512 = "SCRAM-SHA-512"
)

// topicNamePattern 是 Kafka 允许的 topic 名：字母、数字、点、下划线、连字符。
var topicNamePattern = regexp.MustCompile(`^[a-zA-Z0-9._-]+$`)

func init() {
	mqueue.Register(Name, driver{})
}

// options 是 connection 块里 driver 之外的项，名字和取值同 Kafka 客户端的配置（点换成下划线）。
type options struct {
	// BootstrapServers 是逗号分隔的 broker 地址，必填。
	BootstrapServers string `mapstructure:"bootstrap_servers"`
	// ClientID 是发给 broker 的客户端 ID，必填。这个连接的所有客户端共用，出现在 broker 的日志和配额里。
	ClientID string `mapstructure:"client_id"`
	// SecurityProtocol 是接入方式，必填：PLAINTEXT、SSL、SASL_PLAINTEXT 或 SASL_SSL。
	SecurityProtocol string `mapstructure:"security_protocol"`
	// SASLMechanism 是 SASL 机制：PLAIN、SCRAM-SHA-256 或 SCRAM-SHA-512。协议是 SASL_ 开头时必填，否则不可以写。
	SASLMechanism string `mapstructure:"sasl_mechanism"`
	// SASLUsername 是 SASL 认证的用户名，填写的条件同 SASLMechanism。
	SASLUsername string `mapstructure:"sasl_username"`
	// SASLPassword 是 SASL 认证的密码，填写的条件同 SASLMechanism。
	SASLPassword string `mapstructure:"sasl_password"`
	// SSLCALocation 是 CA 证书文件（PEM）的路径，可以不写：不写时用系统的根证书。协议是 SSL、SASL_SSL 时才可以写。
	SSLCALocation string `mapstructure:"ssl_ca_location"`
}

// usesSASL 报告协议是否要 SASL 认证。
func (o options) usesSASL() bool {
	return o.SecurityProtocol == protocolSASLPlaintext || o.SecurityProtocol == protocolSASLSSL
}

// usesTLS 报告协议是否用 TLS 连接。
func (o options) usesTLS() bool {
	return o.SecurityProtocol == protocolSSL || o.SecurityProtocol == protocolSASLSSL
}

// brokers 返回 bootstrap_servers 里的地址，去掉空白和空项。
func (o options) brokers() []string {
	var out []string
	for s := range strings.SplitSeq(o.BootstrapServers, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// validate 校验连接参数，每条错误以项名开头。
func (o options) validate() []error {
	var errs []error
	if len(o.brokers()) == 0 {
		errs = append(errs, errors.New("bootstrap_servers: required"))
	}
	if o.ClientID == "" {
		errs = append(errs, errors.New("client_id: required"))
	}
	known := true
	switch o.SecurityProtocol {
	case "":
		known = false
		errs = append(errs, errors.New("security_protocol: required, PLAINTEXT, SSL, SASL_PLAINTEXT or SASL_SSL"))
	case protocolPlaintext, protocolSSL, protocolSASLPlaintext, protocolSASLSSL:
	default:
		known = false
		errs = append(errs, fmt.Errorf("security_protocol: invalid value %q, must be PLAINTEXT, SSL, SASL_PLAINTEXT or SASL_SSL", o.SecurityProtocol))
	}
	if !known { // 协议不对时，下面几项该不该写无从判断，只查取值
		if o.SASLMechanism != "" && !validMechanism(o.SASLMechanism) {
			errs = append(errs, invalidMechanism(o.SASLMechanism))
		}
		return errs
	}
	fields := []struct{ key, value string }{
		{"sasl_mechanism", o.SASLMechanism},
		{"sasl_username", o.SASLUsername},
		{"sasl_password", o.SASLPassword},
	}
	for _, f := range fields {
		switch {
		case o.usesSASL() && f.value == "":
			errs = append(errs, fmt.Errorf("%s: required when security_protocol is %s", f.key, o.SecurityProtocol))
		case !o.usesSASL() && f.value != "":
			errs = append(errs, fmt.Errorf("%s: not allowed when security_protocol is %s", f.key, o.SecurityProtocol))
		}
	}
	if o.usesSASL() && o.SASLMechanism != "" && !validMechanism(o.SASLMechanism) {
		errs = append(errs, invalidMechanism(o.SASLMechanism))
	}
	if o.SSLCALocation != "" && !o.usesTLS() {
		errs = append(errs, fmt.Errorf("ssl_ca_location: not allowed when security_protocol is %s", o.SecurityProtocol))
	}
	return errs
}

// validMechanism 报告 m 是不是支持的 SASL 机制。
func validMechanism(m string) bool {
	return m == mechanismPlain || m == mechanismScramSHA256 || m == mechanismScramSHA512
}

// invalidMechanism 返回 sasl_mechanism 取值不对的错误。
func invalidMechanism(m string) error {
	return fmt.Errorf("sasl_mechanism: invalid value %q, must be PLAIN, SCRAM-SHA-256 or SCRAM-SHA-512", m)
}

// clientOpts 返回各客户端共用的 franz-go 参数：broker、客户端 ID、认证、TLS、日志。o 已经通过校验。
func (o options) clientOpts(logger *slog.Logger) ([]kgo.Opt, error) {
	opts := []kgo.Opt{
		kgo.SeedBrokers(o.brokers()...),
		kgo.ClientID(o.ClientID),
		kgo.WithLogger(kgoLogger{logger}),
	}
	if o.usesSASL() {
		var mech sasl.Mechanism
		switch o.SASLMechanism {
		case mechanismPlain:
			mech = plain.Auth{User: o.SASLUsername, Pass: o.SASLPassword}.AsMechanism()
		case mechanismScramSHA256:
			mech = scram.Auth{User: o.SASLUsername, Pass: o.SASLPassword}.AsSha256Mechanism()
		default:
			mech = scram.Auth{User: o.SASLUsername, Pass: o.SASLPassword}.AsSha512Mechanism()
		}
		opts = append(opts, kgo.SASL(mech))
	}
	if o.usesTLS() {
		cfg := &tls.Config{MinVersion: tls.VersionTLS12}
		if o.SSLCALocation != "" {
			pem, err := os.ReadFile(o.SSLCALocation)
			if err != nil {
				return nil, fmt.Errorf("ssl_ca_location: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pem) {
				return nil, fmt.Errorf("ssl_ca_location: no PEM certificate found in %s", o.SSLCALocation)
			}
			cfg.RootCAs = pool
		}
		opts = append(opts, kgo.DialTLSConfig(cfg))
	}
	return opts, nil
}

// producerOptions 是一个生产者里 name、delivery_timeout 之外的项，都必填，名字和取值同 Kafka 生产者的配置。
type producerOptions struct {
	// Acks 是等多少副本确认：all 等所有同步副本，1 只等 leader。
	Acks string `mapstructure:"acks"`
	// EnableIdempotence 是否开启幂等写入：broker 对客户端自己重发的请求去重。为 true 时 acks 必须是 all。
	EnableIdempotence *bool `mapstructure:"enable_idempotence"`
	// CompressionType 是压缩方式：none、gzip、snappy、lz4 或 zstd。
	CompressionType string `mapstructure:"compression_type"`
}

// validate 校验生产者的参数，每条错误以项名开头。
func (o producerOptions) validate() []error {
	var errs []error
	switch o.Acks {
	case "":
		errs = append(errs, errors.New("acks: required, all or 1"))
	case "all", "1":
	default:
		errs = append(errs, fmt.Errorf("acks: invalid value %q, must be all or 1", o.Acks))
	}
	switch {
	case o.EnableIdempotence == nil:
		errs = append(errs, errors.New("enable_idempotence: required"))
	case *o.EnableIdempotence && o.Acks == "1":
		errs = append(errs, errors.New("enable_idempotence: must be false when acks is 1, idempotence requires acks to be all"))
	}
	if o.CompressionType == "" {
		errs = append(errs, errors.New("compression_type: required, none, gzip, snappy, lz4 or zstd"))
	} else if _, ok := compression(o.CompressionType); !ok {
		errs = append(errs, fmt.Errorf("compression_type: invalid value %q, must be none, gzip, snappy, lz4 or zstd", o.CompressionType))
	}
	return errs
}

// compression 把 compression_type 的取值转成 franz-go 的压缩方式。
func compression(name string) (kgo.CompressionCodec, bool) {
	switch name {
	case "none":
		return kgo.NoCompression(), true
	case "gzip":
		return kgo.GzipCompression(), true
	case "snappy":
		return kgo.SnappyCompression(), true
	case "lz4":
		return kgo.Lz4Compression(), true
	case "zstd":
		return kgo.ZstdCompression(), true
	}
	return kgo.CompressionCodec{}, false
}

// minRecordTimeout 是 franz-go 允许的最短的 RecordDeliveryTimeout。
const minRecordTimeout = time.Second

// clientOpts 返回这个生产者的客户端的参数，timeout 是它的 delivery_timeout。o 已经通过校验。
func (o producerOptions) clientOpts(timeout time.Duration) []kgo.Opt {
	codec, _ := compression(o.CompressionType)
	opts := []kgo.Opt{
		kgo.ProducerBatchCompression(codec),
		// 调用方提前返回后，记录还在后台发（见 produceAll），从发送算起过了 delivery_timeout 就放弃
		kgo.RecordDeliveryTimeout(max(timeout, minRecordTimeout)),
	}
	if o.Acks == "1" {
		opts = append(opts, kgo.RequiredAcks(kgo.LeaderAck()))
	} else {
		opts = append(opts, kgo.RequiredAcks(kgo.AllISRAcks()))
	}
	if *o.EnableIdempotence {
		// 幂等写入时 franz-go 默认不肯放弃已经发出去过的记录，Kafka 一直不恢复就一直重试。打开这一项，
		// 过了 delivery_timeout 就放弃；代价是之后调用方自己重发的那一条 broker 去不了重，这本来就由处理函数去重
		opts = append(opts, kgo.AllowIdempotentProduceCancellation())
	} else {
		opts = append(opts, kgo.DisableIdempotentWrite())
	}
	return opts
}

// driver 实现 mqueue.Driver。
type driver struct{}

// ValidateConnection 实现 mqueue.Driver。
func (driver) ValidateConnection(opts map[string]any) error {
	var o options
	err := mqueue.DecodeOptions(opts, &o)
	return errors.Join(append(o.validate(), err)...)
}

// ValidateProducer 实现 mqueue.Driver。
func (driver) ValidateProducer(opts map[string]any) error {
	var o producerOptions
	err := mqueue.DecodeOptions(opts, &o)
	return errors.Join(append(o.validate(), err)...)
}

// ValidateTopic 实现 mqueue.Driver：Kafka 的 topic 名只能有字母、数字、点、下划线、连字符，最长 249 个字符，
// 不可以是 . 或 ..。
func (driver) ValidateTopic(name string) error {
	switch {
	case name == "." || name == "..":
		return fmt.Errorf("invalid name %q, a kafka topic cannot be named . or ..", name)
	case len(name) > maxTopicNameLength:
		return fmt.Errorf("invalid name %q, a kafka topic name has at most %d characters", name, maxTopicNameLength)
	case !topicNamePattern.MatchString(name):
		return fmt.Errorf("invalid name %q, a kafka topic name has only letters, digits, '.', '_' and '-'", name)
	}
	return nil
}

// ValidateGroup 实现 mqueue.Driver：Kafka 对消费组 ID 没有字符上的限制，mqueue 自己已经查过不为空、没有空白。
// 托管平台自己加的限制（如必须带实例前缀）由平台在建消费组、提交位置时报出。
func (driver) ValidateGroup(string) error { return nil }

// Open 实现 mqueue.Driver：创建管理用的客户端、每个生产者各一个客户端、写死信用的客户端。franz-go 的客户端
// 用到时才连 broker，所以这里不连后端；地址写得不对、CA 证书读不出来在这里报错。
func (driver) Open(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	var o options
	if err := mqueue.DecodeOptions(cfg.Options, &o); err != nil {
		return nil, err
	}
	if err := errors.Join(o.validate()...); err != nil {
		return nil, err
	}
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	base, err := o.clientOpts(logger)
	if err != nil {
		return nil, err
	}
	c := &conn{name: cfg.Name, base: base, logger: logger, producers: make(map[string]*kgo.Client, len(cfg.Producers))}
	if c.adm, err = kgo.NewClient(base...); err != nil {
		return nil, err
	}
	c.kadm = kadm.NewClient(c.adm)
	if c.dead, err = newDeadLetterProducer(base, maxBatchBytes); err != nil {
		c.Close()
		return nil, err
	}
	for _, p := range cfg.Producers {
		var po producerOptions
		if err := mqueue.DecodeOptions(p.Options, &po); err != nil {
			c.Close()
			return nil, fmt.Errorf("producer %s: %w", p.Name, err)
		}
		if err := errors.Join(po.validate()...); err != nil {
			c.Close()
			return nil, fmt.Errorf("producer %s: %w", p.Name, err)
		}
		cl, err := newProducer(base, po.clientOpts(p.DeliveryTimeout)...)
		if err != nil {
			c.Close()
			return nil, fmt.Errorf("producer %s: %w", p.Name, err)
		}
		c.producers[p.Name] = cl
	}
	return c, nil
}

// newProducer 创建一个发送用的客户端。分区用和 Kafka 的 Java 客户端一样的算法：有 key 的按 murmur2 对分区数取模
// （等于 mqueue.KeyPartition），没有 key 的分散到各个分区。不自动建 topic（franz-go 默认就不建）。
func newProducer(base []kgo.Opt, opts ...kgo.Opt) (*kgo.Client, error) {
	all := append(slices.Clone(base),
		kgo.RecordPartitioner(kgo.StickyKeyPartitioner(nil)),
		kgo.ProducerLinger(0), // 发送是同步的，不等凑批；并发发送时照样会合批
		kgo.ProducerBatchMaxBytes(maxBatchBytes),
	)
	return kgo.NewClient(append(all, opts...)...)
}

// deadLetterRecordTimeout 是一条死信在客户端里最多留多久，和 mqueue 写一次死信最多等的时间一样：
// 过了就放弃，不和 mqueue 重新写的那一条都写进去。
const deadLetterRecordTimeout = time.Minute

// newDeadLetterProducer 创建一个写死信用的客户端，一个批次最多 maxBytes 字节。固定等所有同步副本确认，
// 不要求幂等写入的权限（RR-051）。
func newDeadLetterProducer(base []kgo.Opt, maxBytes int32) (*kgo.Client, error) {
	return newProducer(base, kgo.RequiredAcks(kgo.AllISRAcks()), kgo.DisableIdempotentWrite(),
		kgo.ProducerBatchMaxBytes(maxBytes), kgo.RecordDeliveryTimeout(deadLetterRecordTimeout))
}

// conn 实现 mqueue.Conn。管理（查看和建 topic、消费组的位置）用一个客户端，每个生产者、写死信各用一个，
// 每次 Consume、Read 另建自己的客户端。
type conn struct {
	name   string
	base   []kgo.Opt // 各客户端共用的参数
	logger *slog.Logger

	adm       *kgo.Client
	kadm      *kadm.Client
	dead      *kgo.Client            // 写死信用
	producers map[string]*kgo.Client // 生产者名 → 客户端，Open 之后不再变化

	known sync.Map // topic 名 → struct{}：确认过在 broker 里存在的 topic，发送前不用再查
}

// Close 实现 mqueue.Conn：关闭所有客户端。
func (c *conn) Close() error {
	for _, cl := range c.producers {
		cl.Close()
	}
	if c.dead != nil {
		c.dead.Close()
	}
	if c.adm != nil {
		c.adm.Close()
	}
	return nil
}

// kgoLogger 把 franz-go 的日志转给 slog。只转 warn 及以上：franz-go 的 info 日志记每次连接、加入消费组，太多。
type kgoLogger struct{ l *slog.Logger }

// Level 返回要记录的最低级别。
func (l kgoLogger) Level() kgo.LogLevel { return kgo.LogLevelWarn }

// Log 记一条日志，keyvals 是交替的 key 和值。
func (l kgoLogger) Log(level kgo.LogLevel, msg string, keyvals ...any) {
	lv := slog.LevelWarn
	if level == kgo.LogLevelError {
		lv = slog.LevelError
	}
	l.l.Log(context.Background(), lv, "kafka: "+msg, keyvals...)
}
