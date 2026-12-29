package mqueue_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/go-viper/mapstructure/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/decodehook"
	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// validConnection 返回一个能通过校验的连接：topic order.created 和死信 topic，生产者 order，
// 消费组 order.inventory（进死信）和 order.statistics（丢弃）。
func validConnection(name string) mqueue.ConnectionConfig {
	c := mqueuetest.MemoryConnection(name, "config-test")
	c.Topics = []mqueue.TopicConfig{
		mqueuetest.Topic("order.created", 6, 168*time.Hour),
		mqueuetest.Topic("order.inventory.dlq", 3, 0),
	}
	c.Producers = []mqueue.ProducerConfig{mqueuetest.Producer("order", nil)}
	c.Consumers = []mqueue.ConsumerConfig{
		mqueuetest.DeadLetter(mqueuetest.Group("order.inventory", "order.created"), "order.inventory.dlq"),
		mqueuetest.Group("order.statistics", "order.created"),
	}
	return c
}

// errorLines 把 errors.Join 合起来的错误拆成一行一条。
func errorLines(err error) []string {
	if err == nil {
		return nil
	}
	return strings.Split(err.Error(), "\n")
}

func TestConfigValidate(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		assert.NoError(t, mqueue.Config{validConnection("main"), validConnection("events")}.Validate())
		assert.NoError(t, mqueue.Config{}.Validate(), "an empty queue section is valid")
		assert.NoError(t, mqueue.Config{mqueuetest.MemoryConnection("main", "x")}.Validate(),
			"topics, producers and consumers can be left out")
	})

	tests := []struct {
		name   string
		modify func(c *mqueue.ConnectionConfig)
		want   []string
	}{
		{"connection name", func(c *mqueue.ConnectionConfig) { c.Name = "" },
			[]string{"queue[0].name: required"}},
		{"whitespace in a name", func(c *mqueue.ConnectionConfig) { c.Topics[0].Name = "order created"; c.Consumers = nil },
			[]string{`queue[main].topics[order created].name: invalid name "order created", must not contain whitespace or control characters`}},
		{"unknown keys", func(c *mqueue.ConnectionConfig) {
			c.Unknown = map[string]any{"defaults": 1}
			c.Topics[0].Unknown = map[string]any{"replicas": 3}
			c.Consumers[0].Unknown = map[string]any{"retry": 1, "commit_interval": "1s"}
		}, []string{
			"queue[main].defaults: unknown key",
			"queue[main].topics[order.created].replicas: unknown key",
			"queue[main].consumers[order.inventory].commit_interval: unknown key",
			"queue[main].consumers[order.inventory].retry: unknown key",
		}},
		{"driver required", func(c *mqueue.ConnectionConfig) { c.Connection = mqueue.BackendConfig{} },
			[]string{"queue[main].connection.driver: required"}},
		{"unknown driver", func(c *mqueue.ConnectionConfig) { c.Connection.Driver = "rabbitmq" },
			[]string{`queue[main].connection.driver: mqueue: unknown driver "rabbitmq", registered drivers: `}},
		{"driver options", func(c *mqueue.ConnectionConfig) {
			c.Connection.Options = map[string]any{"dsn": "x"}
			c.Producers[0].Options = map[string]any{"acks": "all"}
		}, []string{
			"queue[main].connection.store: required",
			"queue[main].connection.dsn: not supported by driver memory",
			"queue[main].producers[order].acks: not supported by driver memory",
		}},
		{"names checked by the driver", func(c *mqueue.ConnectionConfig) {
			c.Topics = append(c.Topics, mqueuetest.Topic("a/b", 1, 0))
			c.Consumers[1].GroupID = "x/y"
		}, []string{
			`queue[main].topics[a/b].name: invalid name "a/b", must not contain '/'`,
			`queue[main].consumers[x/y].group_id: invalid name "x/y", must not contain '/'`,
		}},
		{"topic", func(c *mqueue.ConnectionConfig) {
			c.Topics = append(c.Topics,
				mqueue.TopicConfig{Name: "a"},
				mqueuetest.Topic("b", 0, -time.Second),
				mqueuetest.Topic("order.created", 1, 0),
				mqueue.TopicConfig{Partitions: mqueuetest.Ptr(1), Retention: mqueuetest.Ptr(time.Duration(0))})
		}, []string{
			"queue[main].topics[a].partitions: required",
			"queue[main].topics[a].retention: required, 0 means forever",
			"queue[main].topics[b].partitions: must be at least 1",
			"queue[main].topics[b].retention: must not be negative, 0 means forever",
			`queue[main].topics[order.created].name: duplicate topic name "order.created"`,
			"queue[main].topics[5].name: required",
		}},
		{"producer", func(c *mqueue.ConnectionConfig) {
			c.Producers = append(c.Producers, mqueue.ProducerConfig{Name: "order"}, mqueue.ProducerConfig{Name: "log", DeliveryTimeout: mqueuetest.Ptr(time.Duration(0))})
		}, []string{
			`queue[main].producers[order].name: duplicate producer name "order"`,
			"queue[main].producers[order].delivery_timeout: required",
			"queue[main].producers[log].delivery_timeout: must be positive",
		}},
		{"every consumer key is required", func(c *mqueue.ConnectionConfig) {
			c.Consumers = []mqueue.ConsumerConfig{{GroupID: "g"}}
		}, []string{
			"queue[main].consumers[g].topics: required, at least one topic",
			"queue[main].consumers[g].auto_offset_reset: required, earliest or latest",
			"queue[main].consumers[g].session_timeout: required",
			"queue[main].consumers[g].auto_commit_interval: required",
			"queue[main].consumers[g].handle_timeout: required",
			"queue[main].consumers[g].backoff: required",
			"queue[main].consumers[g].attempts: required",
			"queue[main].consumers[g].on_exhausted: required, dead_letter or drop",
		}},
		{"consumer values", func(c *mqueue.ConnectionConfig) {
			g := &c.Consumers[1]
			g.Topics = []string{"order.created", "order.created", "order.paid", ""}
			g.AutoOffsetReset = "newest"
			g.SessionTimeout = mqueuetest.Ptr(time.Duration(0))
			g.AutoCommitInterval = mqueuetest.Ptr(-time.Second)
			g.HandleTimeout = mqueuetest.Ptr(-time.Second)
			g.Backoff = mqueuetest.Ptr(2 * time.Hour)
			g.Attempts = mqueuetest.Ptr(0)
			g.OnExhausted = "retry"
		}, []string{
			`queue[main].consumers[order.statistics].topics[1]: duplicate topic "order.created"`,
			`queue[main].consumers[order.statistics].topics[2]: topic "order.paid" is not declared in queue[main].topics`,
			"queue[main].consumers[order.statistics].topics[3]: must not be empty",
			`queue[main].consumers[order.statistics].auto_offset_reset: invalid value "newest", must be earliest or latest`,
			"queue[main].consumers[order.statistics].session_timeout: must be positive",
			"queue[main].consumers[order.statistics].auto_commit_interval: must not be negative",
			"queue[main].consumers[order.statistics].handle_timeout: must be positive",
			"queue[main].consumers[order.statistics].backoff: must not be more than 1h0m0s",
			"queue[main].consumers[order.statistics].attempts: must be at least 1",
			`queue[main].consumers[order.statistics].on_exhausted: invalid value "retry", must be dead_letter or drop`,
		}},
		{"duplicate group id", func(c *mqueue.ConnectionConfig) { c.Consumers[1].GroupID = "order.inventory" },
			[]string{`queue[main].consumers[order.inventory].group_id: duplicate group_id "order.inventory"`}},
		{"drop has no dead letter", func(c *mqueue.ConnectionConfig) {
			c.Consumers[1].DeadLetterTopic = "order.inventory.dlq"
			c.Consumers[1].DeadLetterGroupID = "x"
		}, []string{
			"queue[main].consumers[order.statistics].dead_letter_topic: not allowed when on_exhausted is drop",
			"queue[main].consumers[order.statistics].dead_letter_group_id: not allowed when on_exhausted is drop",
		}},
		{"dead letter required", func(c *mqueue.ConnectionConfig) {
			c.Consumers[0].DeadLetterTopic = ""
			c.Consumers[0].DeadLetterGroupID = ""
		}, []string{
			"queue[main].consumers[order.inventory].dead_letter_topic: required when on_exhausted is dead_letter",
			"queue[main].consumers[order.inventory].dead_letter_group_id: required when on_exhausted is dead_letter",
		}},
		{"dead letter topic must be declared", func(c *mqueue.ConnectionConfig) { c.Consumers[0].DeadLetterTopic = "order.dlq" },
			[]string{`queue[main].consumers[order.inventory].dead_letter_topic: topic "order.dlq" is not declared in queue[main].topics`}},
		{"dead letter topic cannot be subscribed to", func(c *mqueue.ConnectionConfig) {
			c.Consumers[1].Topics = []string{"order.inventory.dlq"}
		}, []string{`queue[main].consumers[order.statistics].topics[0]: topic "order.inventory.dlq" is the dead letter topic of consumer group "order.inventory", it cannot be subscribed to`}},
		{"dead letter topic and group belong to one group", func(c *mqueue.ConnectionConfig) {
			c.Consumers[1] = mqueuetest.DeadLetter(c.Consumers[1], "order.inventory.dlq")
			c.Consumers[1].DeadLetterGroupID = "order.inventory.dead-letter"
		}, []string{
			`queue[main].consumers[order.statistics].dead_letter_topic: topic "order.inventory.dlq" is already the dead letter topic of consumer group "order.inventory"`,
			`queue[main].consumers[order.statistics].dead_letter_group_id: "order.inventory.dead-letter" is already the dead letter group of consumer group "order.inventory"`,
		}},
		{"dead letter group is a group of its own", func(c *mqueue.ConnectionConfig) {
			c.Consumers[0].DeadLetterGroupID = "order.statistics"
		}, []string{`queue[main].consumers[order.inventory].dead_letter_group_id: "order.statistics" is also a group_id, the dead letter group must be a group of its own`}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := validConnection("main")
			tt.modify(&c)
			err := mqueue.Config{c}.Validate()
			require.Error(t, err)
			lines := errorLines(err)
			for _, want := range tt.want {
				assert.True(t, containsPrefix(lines, want), "missing %q in\n%s", want, err)
			}
			assert.Len(t, lines, len(tt.want), "every mistake is reported once:\n%s", err)
		})
	}

	t.Run("every mistake at once", func(t *testing.T) {
		a, b := validConnection("main"), validConnection("main")
		a.Topics[0].Partitions = nil
		b.Consumers[0].Attempts = nil
		err := mqueue.Config{a, b}.Validate()
		assert.Equal(t, []string{
			"queue[main].topics[order.created].partitions: required",
			`queue[main].name: duplicate connection name "main"`,
			"queue[main].consumers[order.inventory].attempts: required",
		}, errorLines(err))
	})

	t.Run("unknown driver wraps ErrUnknownDriver", func(t *testing.T) {
		c := validConnection("main")
		c.Connection.Driver = "rabbitmq"
		assert.ErrorIs(t, mqueue.Config{c}.Validate(), mqueue.ErrUnknownDriver)
	})
}

// containsPrefix 报告 lines 里有没有以 prefix 开头的一行。
func containsPrefix(lines []string, prefix string) bool {
	for _, l := range lines {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

func TestConfigDecode(t *testing.T) {
	// 配置文件里的写法：数值和时间是字符串（${VAR} 展开后），不认识的项收进 Unknown
	raw := []any{map[string]any{
		"name":       "main",
		"connection": map[string]any{"driver": "memory", "store": "decode"},
		"topics":     []any{map[string]any{"name": "order.created", "partitions": "6", "retention": "168h"}},
		"producers":  []any{map[string]any{"name": "order", "delivery_timeout": "5s"}},
		"consumers": []any{map[string]any{
			"group_id": "order.inventory", "topics": []any{"order.created"}, "auto_offset_reset": "earliest",
			"session_timeout": "45s", "auto_commit_interval": "1s", "handle_timeout": "30s", "attempts": "5",
			"backoff": "1s", "on_exhausted": "drop", "retries": 3,
		}},
	}}
	var cfg mqueue.Config
	d, err := mapstructure.NewDecoder(&mapstructure.DecoderConfig{
		DecodeHook: decodehook.Duration(), WeaklyTypedInput: true, ErrorUnused: true, Result: &cfg,
	})
	require.NoError(t, err)
	require.NoError(t, d.Decode(raw))
	require.Len(t, cfg, 1)
	assert.Equal(t, map[string]any{"store": "decode"}, cfg[0].Connection.Options)
	assert.Equal(t, 6, *cfg[0].Topics[0].Partitions)
	assert.Equal(t, 168*time.Hour, *cfg[0].Topics[0].Retention)
	assert.Equal(t, 5*time.Second, *cfg[0].Producers[0].DeliveryTimeout)
	assert.Equal(t, 5, *cfg[0].Consumers[0].Attempts)
	assert.Equal(t, []string{"queue[main].consumers[order.inventory].retries: unknown key"}, errorLines(cfg.Validate()))
}

func TestNew(t *testing.T) {
	t.Run("invalid config", func(t *testing.T) {
		c := validConnection("main")
		c.Topics[0].Partitions = nil
		_, err := mqueue.New(mqueue.Config{c}, mqueue.Env{})
		assert.EqualError(t, err, "queue[main].topics[order.created].partitions: required")
	})

	t.Run("connections", func(t *testing.T) {
		m, err := mqueue.New(mqueue.Config{validConnection("main"), validConnection("events")}, mqueue.Env{})
		require.NoError(t, err)
		t.Cleanup(func() { assert.NoError(t, m.Close()) })

		var names []string
		for _, c := range m.Connections() {
			names = append(names, c.Name())
		}
		assert.Equal(t, []string{"main", "events"}, names)
		c, err := m.Connection("main")
		require.NoError(t, err)
		assert.Same(t, c, m.MustConnection("main"))
		assert.Equal(t, mqueuetest.MemoryDriver, c.Driver())

		_, err = m.Connection("kafka")
		assert.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
		assert.Panics(t, func() { m.MustConnection("kafka") })

		p, err := c.Producer("order")
		require.NoError(t, err)
		assert.Same(t, p, c.MustProducer("order"))
		assert.Equal(t, "order", p.Name())
		_, err = c.Producer("log")
		assert.ErrorIs(t, err, mqueue.ErrProducerNotFound)
		assert.Panics(t, func() { c.MustProducer("log") })

		assert.Equal(t, []mqueue.TopicSpec{
			{Name: "order.created", Partitions: 6, Retention: 168 * time.Hour},
			{Name: "order.inventory.dlq", Partitions: 3, Retention: 0},
		}, c.TopicSpecs())
		assert.Equal(t, []mqueue.GroupInfo{
			{GroupID: "order.inventory", Connection: "main", Topics: []string{"order.created"}, AutoOffsetReset: mqueue.OffsetEarliest,
				OnExhausted: mqueue.ExhaustedDeadLetter, DeadLetterTopic: "order.inventory.dlq", DeadLetterGroupID: "order.inventory.dead-letter"},
			{GroupID: "order.statistics", Connection: "main", Topics: []string{"order.created"}, AutoOffsetReset: mqueue.OffsetEarliest,
				OnExhausted: mqueue.ExhaustedDrop},
		}, c.Groups())
		assert.NoError(t, m.Close())
		assert.NoError(t, m.Close(), "closing twice is fine")
	})
}

func TestConsumerRegistration(t *testing.T) {
	m, err := mqueue.New(mqueue.Config{validConnection("main"), validConnection("events")}, mqueue.Env{})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	main, events := m.MustConnection("main"), m.MustConnection("events")

	err = m.CheckConsumers()
	require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
	assert.Len(t, errorLines(err), 4, "every group without a consumer is reported:\n%s", err)

	inv := main.MustConsumer("order.inventory", noop)
	assert.Equal(t, "order.inventory", inv.GroupID())
	assert.Same(t, main, inv.Connection())
	assert.Equal(t, "order.inventory.dlq", inv.Info().DeadLetterTopic)

	_, err = main.Consumer("order.inventory", noop)
	assert.ErrorIs(t, err, mqueue.ErrInvalidConsumer, "one handler per group")
	_, err = main.Consumer("order.statistics", nil)
	assert.ErrorIs(t, err, mqueue.ErrInvalidConsumer, "a handler is required")
	_, err = main.Consumer("order.shipping", noop)
	assert.ErrorIs(t, err, mqueue.ErrGroupNotFound)
	assert.Panics(t, func() { main.MustConsumer("order.shipping", noop) })

	stats := main.MustConsumer("order.statistics", noop)
	events.MustConsumer("order.statistics", noop)
	err = m.CheckConsumers()
	assert.Equal(t, []string{
		"mqueue: invalid consumer: queue[events].consumers[order.inventory] is configured, but no consumer is registered for it: " +
			"register a consumer for it or remove it from the config",
	}, errorLines(err))

	events.MustConsumer("order.inventory", noop)
	assert.NoError(t, m.CheckConsumers())
	assert.Equal(t, []*mqueue.Consumer{inv, stats}, main.Consumers(), "in the order of the config")
	assert.Len(t, m.Consumers(), 4)
}

func TestPermanent(t *testing.T) {
	cause := errors.New("bad format")
	err := mqueue.Permanent(cause)
	assert.True(t, mqueue.IsPermanent(err))
	assert.ErrorIs(t, err, cause)
	assert.EqualError(t, err, "bad format")
	assert.True(t, mqueue.IsPermanent(errors.Join(errors.New("x"), err)), "found when wrapped")
	assert.False(t, mqueue.IsPermanent(cause))
	assert.NoError(t, mqueue.Permanent(nil))
}
