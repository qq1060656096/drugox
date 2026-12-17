package mqueue_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
)

// noop 是什么都不做的处理函数。
func noop(context.Context, mqueue.TopicMessage) error { return nil }

// openMain 按 validConnection 打开连接 main，数据放在一个新的 memory 存储里，返回连接和存储名。
// createTopics 为 true 时把声明的 topic 都建出来。
func openMain(t *testing.T, createTopics bool, modify ...func(c *mqueue.ConnectionConfig)) (*mqueue.Manager, *mqueue.Connection, string) {
	t.Helper()
	store := t.Name() + "-" + time.Now().Format(time.RFC3339Nano)
	c := validConnection("main")
	c.Connection.Options = map[string]any{"store": store}
	for _, f := range modify {
		f(&c)
	}
	m, err := mqueue.New(mqueue.Config{c}, mqueue.Env{}, mqueue.WithLogger(discard))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	conn := m.MustConnection("main")
	if createTopics {
		for _, spec := range conn.TopicSpecs() {
			_, err := conn.CreateTopic(context.Background(), spec.Name)
			require.NoError(t, err)
		}
	}
	return m, conn, store
}

func TestSend(t *testing.T) {
	_, c, store := openMain(t, true)
	p := c.MustProducer("order")
	ctx := context.Background()

	t.Run("results", func(t *testing.T) {
		res, err := p.Send(ctx, "order.created", mqueue.Message{Key: "A1001", Value: []byte("a")}, mqueue.Message{Key: "A1001", Value: []byte("b")})
		require.NoError(t, err)
		require.Len(t, res, 2)
		assert.Equal(t, mqueue.KeyPartition("A1001", 6), res[0].Partition)
		assert.Equal(t, res[0].Partition, res[1].Partition)
		assert.Equal(t, res[0].Offset+1, res[1].Offset)

		res, err = p.Send(ctx, "order.created")
		assert.NoError(t, err)
		assert.Nil(t, res, "nothing to send")
	})

	t.Run("checked before sending", func(t *testing.T) {
		tests := []struct {
			name  string
			topic string
			msgs  []mqueue.Message
			want  error
			msg   string
		}{
			{"undeclared topic", "order.paid", []mqueue.Message{{}}, mqueue.ErrTopicNotAllowed,
				`mqueue: send to order.paid: mqueue: topic not allowed: it is not declared in queue[main].topics`},
			{"dead letter topic", "order.inventory.dlq", []mqueue.Message{{}}, mqueue.ErrTopicNotAllowed,
				"mqueue: send to order.inventory.dlq: mqueue: topic not allowed: it is the dead letter topic of consumer group order.inventory"},
			{"reserved header", "order.created", []mqueue.Message{{}, {Headers: map[string]string{"mqueue.attempts": "1"}}}, mqueue.ErrReservedHeader, ""},
			{"tenant header", "order.created", []mqueue.Message{{Headers: map[string]string{mtenant.Key: "acme"}}}, mqueue.ErrReservedHeader, ""},
			{"too large", "order.created", []mqueue.Message{{Value: []byte("ok")}, {Key: "k", Value: make([]byte, mqueue.MaxMessageBytes)}}, mqueue.ErrMessageTooLarge,
				"mqueue: send to order.created: mqueue: message too large: message 1 has 1024001 bytes, at most 1024000"},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				before := lagOf(t, c, "order.statistics")
				_, err := p.Send(ctx, tt.topic, tt.msgs...)
				require.ErrorIs(t, err, tt.want)
				if tt.msg != "" {
					assert.EqualError(t, err, tt.msg)
				}
				assert.Equal(t, before, lagOf(t, c, "order.statistics"), "nothing is sent")
			})
		}
	})

	t.Run("invalid tenant id", func(t *testing.T) {
		before := lagOf(t, c, "order.statistics")
		_, err := p.Send(mtenant.WithID(ctx, "a b"), "order.created", mqueue.Message{})
		require.ErrorIs(t, err, mtenant.ErrInvalidID)
		assert.EqualError(t, err, `mqueue: send to order.created: mtenant: invalid id "a b"`)
		assert.Equal(t, before, lagOf(t, c, "order.statistics"), "nothing is sent")
	})

	t.Run("exactly the size limit", func(t *testing.T) {
		_, err := p.Send(ctx, "order.created", mqueue.Message{Key: "k", Value: make([]byte, mqueue.MaxMessageBytes-1)})
		assert.NoError(t, err)
	})

	t.Run("delivery_timeout", func(t *testing.T) {
		_, c, _ := openMain(t, true, func(c *mqueue.ConnectionConfig) {
			c.Producers[0].DeliveryTimeout = mqueuetest.Ptr(time.Nanosecond)
		})
		_, err := c.MustProducer("order").Send(ctx, "order.created", mqueue.Message{})
		assert.ErrorIs(t, err, context.DeadlineExceeded, "the send gets delivery_timeout as its deadline")
	})

	t.Run("backend errors are returned", func(t *testing.T) {
		boom := errors.New("connection reset")
		mqueuetest.FailNext(store, mqueuetest.OpSend, 1, boom)
		_, err := p.Send(ctx, "order.created", mqueue.Message{})
		assert.ErrorIs(t, err, boom)
		assert.True(t, strings.HasPrefix(err.Error(), "mqueue: send to order.created: "))
	})

	t.Run("missing topic", func(t *testing.T) {
		_, c, _ := openMain(t, false)
		_, err := c.MustProducer("order").Send(ctx, "order.created", mqueue.Message{})
		assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	})
}

// lagOf 返回消费组 groupID 在所有分区上的积压之和。
func lagOf(t *testing.T, c *mqueue.Connection, groupID string) int64 {
	t.Helper()
	lags, err := c.Lag(context.Background(), groupID)
	require.NoError(t, err)
	var n int64
	for _, l := range lags {
		n += l.Lag
	}
	return n
}
