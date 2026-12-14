package mqueue_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// noop 是什么都不做的处理函数。
func noop(context.Context, mqueue.Message) error { return nil }

// stores 给每次调用 storeConfig 一个新的存储名：memory 的存储在整个进程里保留，-count 大于 1 时也不能复用。
var stores atomic.Int64

// storeConfig 返回 validConfig，default 连接使用一个新的 memory 存储。
func storeConfig(t *testing.T) mqueue.Config {
	cfg := validConfig()
	store := fmt.Sprintf("%s_%d", t.Name(), stores.Add(1))
	cfg.Connections["default"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver, Options: map[string]any{"store": store}}
	return cfg
}

// sendEmail 是和 validConfig 对应的消费者。
func sendEmail() mqueue.Consumer {
	return mqueue.Consumer{Name: "send_email", Topics: []string{"orders"}, Handler: noop}
}

func TestConsumerValidate(t *testing.T) {
	require.NoError(t, sendEmail().Validate())
	cases := []struct {
		name string
		c    mqueue.Consumer
		want string
	}{
		{"empty name", mqueue.Consumer{Topics: []string{"a"}, Handler: noop}, `name ""`},
		{"upper case name", mqueue.Consumer{Name: "SendEmail", Topics: []string{"a"}, Handler: noop}, `name "SendEmail"`},
		{"reserved name", mqueue.Consumer{Name: mqueue.DefaultConsumer, Topics: []string{"a"}, Handler: noop}, `name "default"`},
		{"name too long", mqueue.Consumer{Name: strings.Repeat("a", 65), Topics: []string{"a"}, Handler: noop}, "at most 64 characters"},
		{"no topics", mqueue.Consumer{Name: "c", Handler: noop}, "consumer c has no topics"},
		{"duplicate topic", mqueue.Consumer{Name: "c", Topics: []string{"a", "a"}, Handler: noop}, "subscribes to topic a twice"},
		{"no handler", mqueue.Consumer{Name: "c", Topics: []string{"a"}}, "consumer c has no Handler"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.c.Validate()
			assert.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
			assert.ErrorContains(t, err, c.want)
		})
	}
}

func TestPermanent(t *testing.T) {
	assert.NoError(t, mqueue.Permanent(nil))
	base := errors.New("bad input")
	err := mqueue.Permanent(base)
	assert.True(t, mqueue.IsPermanent(err))
	assert.True(t, mqueue.IsPermanent(errors.Join(errors.New("x"), err)), "wrapped permanent error")
	assert.ErrorIs(t, err, base)
	assert.Equal(t, "bad input", err.Error())
	assert.False(t, mqueue.IsPermanent(base))
}

func TestNewBindsConsumers(t *testing.T) {
	cases := []struct {
		name      string
		mutate    func(c *mqueue.Config)
		consumers []mqueue.Consumer
		want      string
	}{
		{"invalid consumer", nil, []mqueue.Consumer{sendEmail(), {Name: "x"}},
			"consumer x has no topics"},
		{"duplicate consumer", nil, []mqueue.Consumer{sendEmail(), sendEmail()},
			`duplicate consumer name "send_email"`},
		{"consumer not configured", nil, []mqueue.Consumer{sendEmail(), {Name: "stats", Topics: []string{"orders"}, Handler: noop}},
			"consumer stats is not configured"},
		{"configured consumer not registered", nil, nil,
			"queue.consumers.send_email is configured, but no consumer named send_email is registered"},
		{"undeclared topic", nil, []mqueue.Consumer{{Name: "send_email", Topics: []string{"payments"}, Handler: noop}},
			"consumer send_email uses topic payments, which is not declared in queue.topics"},
		{"subscribes to dead letter topic", func(c *mqueue.Config) {
			c.Consumers["stats"] = mqueue.ConsumerConfig{DeadLetterTopic: ptr("")}
		}, []mqueue.Consumer{sendEmail(), {Name: "stats", Topics: []string{"dlq"}, Handler: noop}},
			"consumer stats subscribes to dlq, which is a dead_letter topic of consumer send_email"},
		{"subscribes to retry topic", nil, []mqueue.Consumer{{Name: "send_email", Topics: []string{"orders", "retry"}, Handler: noop}},
			"consumer send_email subscribes to retry, which is a retry topic of consumer send_email"},
		{"topics on different connections", func(c *mqueue.Config) {
			c.Connections["other"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver, Options: map[string]any{"store": "other"}}
			setTopic(c, "dlq", func(tc *mqueue.TopicConfig) { tc.Connection = "other" })
		}, []mqueue.Consumer{sendEmail()},
			"consumer send_email uses topic dlq on connection other, but its other topics are on connection default"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := storeConfig(t)
			if c.mutate != nil {
				c.mutate(&cfg)
			}
			_, err := mqueue.New(cfg, mqueue.Env{}, c.consumers)
			assert.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
			assert.ErrorContains(t, err, c.want)
		})
	}

	t.Run("invalid config", func(t *testing.T) {
		cfg := storeConfig(t)
		delete(cfg.Consumers, mqueue.DefaultConsumer)
		_, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail()})
		assert.ErrorContains(t, err, "queue.consumers.default: required")
	})
	t.Run("driver error", func(t *testing.T) {
		cfg := storeConfig(t)
		cfg.Connections["default"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver}
		_, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail()})
		assert.EqualError(t, err, "mqueue: open connection default: store is required")
	})
	t.Run("unknown driver option", func(t *testing.T) {
		cfg := storeConfig(t)
		cfg.Connections["default"].Options["nope"] = 1
		_, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail()})
		assert.ErrorContains(t, err, "nope")
	})
}

func TestManagerLookups(t *testing.T) {
	cfg := storeConfig(t)
	// unused 连接没有被任何 topic 用到，不会创建；它的参数不合法也不影响
	cfg.Connections["unused"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver}
	m, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })

	tp, err := m.Topic("orders")
	require.NoError(t, err)
	assert.Equal(t, "orders", tp.Name())
	assert.Equal(t, 2, tp.Partitions())
	assert.Same(t, tp, m.MustTopic("orders"), "same topic every time")

	_, err = m.Topic("payments")
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	_, err = m.Topic("retry")
	assert.ErrorIs(t, err, mqueue.ErrReservedTopic)
	assert.ErrorContains(t, err, "retry is a retry topic of consumer send_email")
	_, err = m.Topic("dlq")
	assert.ErrorIs(t, err, mqueue.ErrReservedTopic)
	assert.Panics(t, func() { m.MustTopic("dlq") })

	_, err = m.Conn("default")
	assert.NoError(t, err)
	_, err = m.Conn("unused")
	assert.ErrorIs(t, err, mqueue.ErrConnNotFound)

	assert.Equal(t, []string{"send_email"}, m.Consumers())
	topics, err := m.ConsumerTopics("send_email")
	require.NoError(t, err)
	assert.Equal(t, []string{"orders", "retry", "dlq"}, topics)
	_, err = m.ConsumerTopics("stats")
	assert.ErrorIs(t, err, mqueue.ErrConsumerNotFound)
	assert.Equal(t, []mqueue.ConsumerInfo{{
		Name:            "send_email",
		Connection:      "default",
		Topics:          []string{"orders"},
		Retry:           []mqueue.RetryConfig{{Delay: time.Second, Topic: "retry"}},
		DeadLetterTopic: "dlq",
	}}, m.ConsumerInfos())
	_, err = m.Lag(t.Context(), "stats")
	assert.ErrorIs(t, err, mqueue.ErrConsumerNotFound)
	assert.ErrorIs(t, m.Run(t.Context(), "stats"), mqueue.ErrConsumerNotFound)
	assert.ErrorIs(t, m.CheckTopics(t.Context(), "payments"), mqueue.ErrTopicNotFound)

	require.NoError(t, m.CreateTopics(t.Context()))
	require.NoError(t, m.CreateTopics(t.Context()), "create topics again")
	infos, err := m.Topics(t.Context())
	require.NoError(t, err)
	require.Len(t, infos, 3)
	assert.Equal(t, mqueue.TopicInfo{
		TopicSpec:  mqueue.TopicSpec{Name: "dlq", Partitions: 1, Retention: 0},
		Connection: "default",
		Role:       mqueue.RoleDeadLetter,
		Consumer:   "send_email",
		Status:     mqueue.TopicStatus{Name: "dlq", Exists: true, Partitions: 1},
	}, infos[0])
	assert.Equal(t, mqueue.RoleTopic, infos[1].Role)
	assert.Empty(t, infos[1].Consumer)
	assert.Equal(t, mqueue.RoleRetry, infos[2].Role)

	assert.NoError(t, m.Close())
	assert.NoError(t, m.Close(), "close twice")
}

func TestCreateTopicsByName(t *testing.T) {
	m, err := mqueue.New(storeConfig(t), mqueue.Env{}, []mqueue.Consumer{sendEmail()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })

	err = m.CreateTopics(t.Context(), "orders", "payments")
	require.ErrorIs(t, err, mqueue.ErrTopicNotFound, "a topic that is not declared")
	assert.ErrorIs(t, m.CheckTopics(t.Context(), "orders"), mqueue.ErrTopicMismatch, "nothing is created on error")

	require.NoError(t, m.CreateTopics(t.Context(), "orders"))
	assert.NoError(t, m.CheckTopics(t.Context(), "orders"))
	assert.ErrorIs(t, m.CheckTopics(t.Context(), "retry"), mqueue.ErrTopicMismatch, "only the named topic is created")
	require.NoError(t, m.CreateTopics(t.Context(), "orders", "retry"), "existing topics are skipped")
	assert.NoError(t, m.CheckTopics(t.Context(), "orders", "retry"))
}

func TestCreateTopic(t *testing.T) {
	cfg := storeConfig(t)
	// spare、broken 没有被 topic 用到，Manager 不创建它们的 Conn；broken 少了 store，创建会失败
	cfg.Connections["spare"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver, Options: map[string]any{"store": t.Name() + "_spare"}}
	cfg.Connections["broken"] = mqueue.ConnectionConfig{Driver: mqueuetest.MemoryDriver}
	m, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail()})
	require.NoError(t, err)
	assert.Equal(t, []string{"broken", "default", "spare"}, m.Connections())
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	conn, err := m.Conn("default")
	require.NoError(t, err)
	status := func(t *testing.T, name string) mqueue.TopicStatus {
		t.Helper()
		sts, err := conn.Topics(t.Context(), []string{name})
		require.NoError(t, err)
		return sts[0]
	}

	t.Run("topic that is not declared", func(t *testing.T) {
		created, err := m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "payments", Partitions: 6})
		require.NoError(t, err)
		assert.True(t, created)
		assert.Equal(t, mqueue.TopicStatus{Name: "payments", Exists: true, Partitions: 6}, status(t, "payments"))

		created, err = m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "payments", Partitions: 6})
		require.NoError(t, err, "create again")
		assert.False(t, created, "the topic already exists")

		_, err = m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "payments", Partitions: 3})
		assert.ErrorContains(t, err, "mqueue: topic payments already has 6 partitions on connection default, not 3")
		assert.Equal(t, 6, status(t, "payments").Partitions, "existing topics are not changed")
	})

	t.Run("declared topic", func(t *testing.T) {
		_, err := m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "orders", Partitions: 6})
		require.ErrorIs(t, err, mqueue.ErrTopicMismatch)
		assert.ErrorContains(t, err, "topic orders is declared on connection default with 2 partitions")
		_, err = m.CreateTopic(t.Context(), "other", mqueue.TopicSpec{Name: "orders", Partitions: 2})
		require.ErrorIs(t, err, mqueue.ErrTopicMismatch, "another connection")
		assert.False(t, status(t, "orders").Exists, "nothing is created on error")

		created, err := m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "orders", Partitions: 2})
		require.NoError(t, err)
		assert.True(t, created)
		assert.NoError(t, m.CheckTopics(t.Context(), "orders"))
	})

	t.Run("invalid", func(t *testing.T) {
		_, err := m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "Payments", Partitions: 1})
		assert.ErrorContains(t, err, `mqueue: invalid topic name "Payments"`)
		_, err = m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: strings.Repeat("a", 250), Partitions: 1})
		assert.ErrorContains(t, err, "at most 249 characters")
		_, err = m.CreateTopic(t.Context(), "default", mqueue.TopicSpec{Name: "refunds"})
		assert.ErrorContains(t, err, "mqueue: topic refunds: partitions must be at least 1")
		_, err = m.CreateTopic(t.Context(), "missing", mqueue.TopicSpec{Name: "refunds", Partitions: 1})
		assert.ErrorIs(t, err, mqueue.ErrConnNotFound)
		assert.False(t, status(t, "refunds").Exists)
	})

	t.Run("connection that no declared topic uses", func(t *testing.T) {
		_, err := m.Conn("spare")
		require.ErrorIs(t, err, mqueue.ErrConnNotFound, "the manager has not opened it")

		created, err := m.CreateTopic(t.Context(), "spare", mqueue.TopicSpec{Name: "refunds", Partitions: 3})
		require.NoError(t, err)
		assert.True(t, created)
		created, err = m.CreateTopic(t.Context(), "spare", mqueue.TopicSpec{Name: "refunds", Partitions: 3})
		require.NoError(t, err, "the topic is in the backend of the connection")
		assert.False(t, created)
		assert.False(t, status(t, "refunds").Exists, "not on the default connection")

		_, err = m.CreateTopic(t.Context(), "broken", mqueue.TopicSpec{Name: "refunds", Partitions: 3})
		assert.EqualError(t, err, "mqueue: open connection broken: store is required")
	})
}

func TestPublishErrors(t *testing.T) {
	m, err := mqueue.New(storeConfig(t), mqueue.Env{}, []mqueue.Consumer{sendEmail()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	tp := m.MustTopic("orders")

	p, err := tp.Publish(t.Context())
	assert.NoError(t, err, "nothing to publish")
	assert.Nil(t, p)
	p, err = tp.Publish(t.Context(), mqueue.Message{Value: []byte("v")})
	assert.ErrorContains(t, err, "mqueue: publish to orders: topic orders does not exist", "driver error is wrapped")
	assert.Nil(t, p, "no results on error")

	require.NoError(t, m.CreateTopics(t.Context()))
	_, err = tp.Publish(t.Context(), mqueue.Message{Value: make([]byte, mqueue.MaxMessageBytes+1)})
	assert.ErrorIs(t, err, mqueue.ErrMessageTooLarge)
	_, err = tp.Publish(t.Context(), mqueue.Message{Value: []byte("v"), Headers: []mqueue.Header{{Key: mqueue.HeaderTenant, Value: []byte("x")}}})
	assert.ErrorIs(t, err, mqueue.ErrReservedHeader)
}

func TestPublishJSON(t *testing.T) {
	m, err := mqueue.New(storeConfig(t), mqueue.Env{}, []mqueue.Consumer{sendEmail()})
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	tp := m.MustTopic("orders")
	_, err = tp.PublishJSON(t.Context(), "k", map[string]int{"id": 1})
	assert.ErrorContains(t, err, "topic orders does not exist", "driver error")

	require.NoError(t, m.CreateTopics(t.Context()))
	_, err = tp.PublishJSON(t.Context(), "k", func() {})
	assert.ErrorContains(t, err, "mqueue: publish to orders: encode json")
	before := time.Now()
	p, err := tp.PublishJSON(t.Context(), "k", map[string]int{"id": 1})
	require.NoError(t, err)
	assert.Equal(t, "0", p.Position, "first message in the partition")
	assert.False(t, p.Time.Before(before), "time defaults to now")

	conn, err := m.Conn("default")
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	got := make(chan mqueue.Record, 2)
	err = conn.Consume(ctx, mqueue.ConsumeOptions{Group: "reader", Topics: []string{"orders"}, Start: mqueue.StartEarliest, SessionTimeout: time.Second},
		func(ctx context.Context, c mqueue.Claim) error {
			r, err := c.Next(ctx)
			if err != nil {
				return nil
			}
			got <- r
			cancel()
			return nil
		})
	require.NoError(t, err)
	r := <-got
	assert.Equal(t, "k", r.Key)
	assert.JSONEq(t, `{"id":1}`, string(r.Value))
}
