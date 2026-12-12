package mqueue_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mqueue"
)

// configYAML 是一份完整的队列配置，和包文档里的示例一致。
const configYAML = `
queue:
  connections:
    default:
      driver: memory
      store: config_test
  topics:
    order_created:
      connection: default
      partitions: 12
      retention: 168h
    order_send_email_retry_10s:
      connection: default
      partitions: 3
      retention: 24h
    order_send_email_dlq:
      connection: default
      partitions: 3
      retention: 0
  consumers:
    default:
      start: earliest
      session_timeout: 45s
      handle_timeout: 30s
      attempts: 3
      backoff: 1s
      commit_interval: 1s
    order_send_email:
      retry:
        - {delay: 10s, topic: order_send_email_retry_10s}
      dead_letter_topic: order_send_email_dlq
      commit_interval: 0
    order_stats:
      dead_letter_topic: ""
`

// loadConfig 把 YAML 写进临时文件，用 mconfig 包加载后解码 queue 段，和 app 读取配置的方式一致。
func loadConfig(t *testing.T, yaml string) mqueue.Config {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	require.NoError(t, os.WriteFile(path, []byte(yaml), 0o600))
	src, err := mconfig.Load(path)
	require.NoError(t, err)
	var cfg mqueue.Config
	require.NoError(t, src.Decode("queue", &cfg))
	return cfg
}

func TestConfigDecode(t *testing.T) {
	cfg := loadConfig(t, configYAML)
	require.NoError(t, cfg.Validate())

	assert.Equal(t, "memory", cfg.Connections["default"].Driver)
	assert.Equal(t, map[string]any{"store": "config_test"}, cfg.Connections["default"].Options)
	assert.Equal(t, mqueue.TopicConfig{Connection: "default", Partitions: 12, Retention: ptr(168 * time.Hour)}, cfg.Topics["order_created"])
	assert.Equal(t, ptr(time.Duration(0)), cfg.Topics["order_send_email_dlq"].Retention, "retention 0 is set, not missing")

	def := cfg.Consumers[mqueue.DefaultConsumer]
	assert.Equal(t, ptr(mqueue.StartEarliest), def.Start)
	assert.Equal(t, ptr(45*time.Second), def.SessionTimeout)
	assert.Equal(t, ptr(3), def.Attempts)

	send := cfg.Consumers["order_send_email"]
	assert.Nil(t, send.Start, "not written means use default")
	assert.Equal(t, ptr(time.Duration(0)), send.CommitInterval, "0 is set, not missing")
	assert.Equal(t, []mqueue.RetryConfig{{Delay: 10 * time.Second, Topic: "order_send_email_retry_10s"}}, send.Retry)
	assert.Equal(t, ptr("order_send_email_dlq"), send.DeadLetterTopic)
	assert.Equal(t, ptr(""), cfg.Consumers["order_stats"].DeadLetterTopic, `"" is set, not missing`)
}

// validConfig 返回一份合法的配置，各用例在它的基础上修改。
func validConfig() mqueue.Config {
	return mqueue.Config{
		Connections: map[string]mqueue.ConnectionConfig{"default": {Driver: mqueuetest.MemoryDriver}},
		Topics: map[string]mqueue.TopicConfig{
			"orders": {Connection: "default", Partitions: 2, Retention: ptr(time.Hour)},
			"retry":  {Connection: "default", Partitions: 1, Retention: ptr(time.Hour)},
			"dlq":    {Connection: "default", Partitions: 1, Retention: ptr(time.Duration(0))},
		},
		Consumers: map[string]mqueue.ConsumerConfig{
			mqueue.DefaultConsumer: {
				Start:          ptr(mqueue.StartEarliest),
				SessionTimeout: ptr(10 * time.Second),
				HandleTimeout:  ptr(5 * time.Second),
				Attempts:       ptr(2),
				Backoff:        ptr(time.Millisecond),
				CommitInterval: ptr(time.Duration(0)),
			},
			"send_email": {
				Retry:           []mqueue.RetryConfig{{Delay: time.Second, Topic: "retry"}},
				DeadLetterTopic: ptr("dlq"),
			},
		},
	}
}

func TestConfigValidate(t *testing.T) {
	require.NoError(t, validConfig().Validate(), "valid config")
	require.NoError(t, mqueue.Config{}.Validate(), "empty config")

	cases := []struct {
		name   string
		mutate func(c *mqueue.Config)
		want   string
	}{
		{"missing driver", func(c *mqueue.Config) { c.Connections["default"] = mqueue.ConnectionConfig{} },
			"queue.connections.default.driver: required"},
		{"unknown driver", func(c *mqueue.Config) { c.Connections["default"] = mqueue.ConnectionConfig{Driver: "nope"} },
			`queue.connections.default.driver: mqueue: unknown driver "nope"`},
		{"invalid connection name", func(c *mqueue.Config) {
			c.Connections["Other"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver}
		},
			"queue.connections.Other: invalid connection name"},
		{"invalid topic name", func(c *mqueue.Config) { c.Topics["1orders"] = c.Topics["orders"] },
			"queue.topics.1orders: invalid topic name"},
		{"topic without connection", func(c *mqueue.Config) { setTopic(c, "orders", func(tc *mqueue.TopicConfig) { tc.Connection = "" }) },
			"queue.topics.orders.connection: required"},
		{"topic with unknown connection", func(c *mqueue.Config) {
			setTopic(c, "orders", func(tc *mqueue.TopicConfig) { tc.Connection = "kafka" })
		},
			`queue.topics.orders.connection: unknown connection "kafka"`},
		{"topic without partitions", func(c *mqueue.Config) { setTopic(c, "orders", func(tc *mqueue.TopicConfig) { tc.Partitions = 0 }) },
			"queue.topics.orders.partitions: required"},
		{"topic without retention", func(c *mqueue.Config) { setTopic(c, "orders", func(tc *mqueue.TopicConfig) { tc.Retention = nil }) },
			"queue.topics.orders.retention: required"},
		{"negative retention", func(c *mqueue.Config) {
			setTopic(c, "orders", func(tc *mqueue.TopicConfig) { tc.Retention = ptr(-time.Second) })
		},
			"queue.topics.orders.retention: must not be negative"},
		{"missing default", func(c *mqueue.Config) { delete(c.Consumers, mqueue.DefaultConsumer) },
			"queue.consumers.default: required"},
		{"default without attempts", func(c *mqueue.Config) { setDefault(c, func(cc *mqueue.ConsumerConfig) { cc.Attempts = nil }) },
			"queue.consumers.default.attempts: required"},
		{"default without commit interval", func(c *mqueue.Config) { setDefault(c, func(cc *mqueue.ConsumerConfig) { cc.CommitInterval = nil }) },
			"queue.consumers.default.commit_interval: required"},
		{"default with retry", func(c *mqueue.Config) {
			setDefault(c, func(cc *mqueue.ConsumerConfig) { cc.Retry = []mqueue.RetryConfig{} })
		}, "queue.consumers.default.retry: not allowed in default"},
		{"default with dead letter topic", func(c *mqueue.Config) {
			setDefault(c, func(cc *mqueue.ConsumerConfig) { cc.DeadLetterTopic = ptr("") })
		},
			"queue.consumers.default.dead_letter_topic: not allowed in default"},
		{"invalid start", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.Start = ptr(mqueue.Start("now")) })
		},
			`queue.consumers.send_email.start: invalid start "now"`},
		{"zero handle timeout", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.HandleTimeout = ptr(time.Duration(0)) })
		},
			"queue.consumers.send_email.handle_timeout: must be positive"},
		{"zero attempts", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.Attempts = ptr(0) })
		},
			"queue.consumers.send_email.attempts: must be at least 1"},
		{"negative backoff", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.Backoff = ptr(-time.Second) })
		},
			"queue.consumers.send_email.backoff: must not be negative"},
		{"invalid consumer name", func(c *mqueue.Config) { c.Consumers["Send"] = mqueue.ConsumerConfig{DeadLetterTopic: ptr("")} },
			"queue.consumers.Send: invalid consumer name"},
		{"missing dead letter topic", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.DeadLetterTopic = nil })
		},
			"queue.consumers.send_email.dead_letter_topic: required"},
		{"unknown dead letter topic", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.DeadLetterTopic = ptr("nope") })
		},
			`queue.consumers.send_email.dead_letter_topic: unknown topic "nope"`},
		{"retry without delay", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.Retry = []mqueue.RetryConfig{{Topic: "retry"}} })
		}, "queue.consumers.send_email.retry[0].delay: must be positive"},
		{"retry without topic", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.Retry = []mqueue.RetryConfig{{Delay: time.Second}} })
		}, "queue.consumers.send_email.retry[0].topic: required"},
		{"retry topic used as dead letter topic", func(c *mqueue.Config) {
			setConsumer(c, "send_email", func(cc *mqueue.ConsumerConfig) { cc.DeadLetterTopic = ptr("retry") })
		}, `queue.consumers.send_email.dead_letter_topic: topic "retry" is already used by queue.consumers.send_email.retry[0].topic`},
		{"dead letter topic shared by consumers", func(c *mqueue.Config) { c.Consumers["stats"] = mqueue.ConsumerConfig{DeadLetterTopic: ptr("dlq")} },
			`queue.consumers.stats.dead_letter_topic: topic "dlq" is already used by queue.consumers.send_email.dead_letter_topic`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := validConfig()
			c.mutate(&cfg)
			assert.ErrorContains(t, cfg.Validate(), c.want)
		})
	}
}

// setTopic 修改 topic name 的配置。
func setTopic(c *mqueue.Config, name string, fn func(tc *mqueue.TopicConfig)) {
	tc := c.Topics[name]
	fn(&tc)
	c.Topics[name] = tc
}

// setConsumer 修改消费者 name 的配置。
func setConsumer(c *mqueue.Config, name string, fn func(cc *mqueue.ConsumerConfig)) {
	cc := c.Consumers[name]
	fn(&cc)
	c.Consumers[name] = cc
}

// setDefault 修改 default 消费者配置。
func setDefault(c *mqueue.Config, fn func(cc *mqueue.ConsumerConfig)) {
	setConsumer(c, mqueue.DefaultConsumer, fn)
}

// ptr 返回 v 的指针，用来填写配置里的可选项。
func ptr[T any](v T) *T { return &v }
