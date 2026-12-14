package mqueue_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestCheckTopicSpec(t *testing.T) {
	_, c, _ := openMain(t, false)
	assert.NoError(t, c.CheckTopicSpec(mqueue.TopicSpec{Name: "order.refunded", Partitions: 6, Retention: 168 * time.Hour}))
	assert.NoError(t, c.CheckTopicSpec(mqueue.TopicSpec{Name: "order.refunded", Partitions: 1}), "0 means forever")
	assert.Equal(t, []string{
		`mqueue: topic "a b" on connection main: name: invalid name "a b", must not contain whitespace or control characters`,
		`mqueue: topic "a b" on connection main: partitions: must be at least 1`,
		`mqueue: topic "a b" on connection main: retention: must not be negative, 0 means forever`,
	}, errorLines(c.CheckTopicSpec(mqueue.TopicSpec{Name: "a b", Retention: -time.Second})))
	assert.Equal(t, []string{
		`mqueue: topic "a/b" on connection main: name: invalid name "a/b", must not contain '/'`,
	}, errorLines(c.CheckTopicSpec(mqueue.TopicSpec{Name: "a/b", Partitions: 1})), "the driver checks the name too")
}

func TestCreateTopicSpec(t *testing.T) {
	_, c, _ := openMain(t, false)
	ctx := context.Background()
	spec := mqueue.TopicSpec{Name: "order.refunded", Partitions: 2, Retention: time.Hour}

	created, err := c.CreateTopicSpec(ctx, spec)
	require.NoError(t, err)
	assert.True(t, created, "a topic that is not declared is created")
	created, err = c.CreateTopicSpec(ctx, spec)
	require.NoError(t, err)
	assert.False(t, created, "an existing topic is left as it is")

	_, err = c.CreateTopic(ctx, "order.refunded")
	assert.ErrorIs(t, err, mqueue.ErrTopicNotAllowed, "CreateTopic still takes declared topics only")

	_, err = c.CreateTopicSpec(ctx, mqueue.TopicSpec{Name: "order.paid"})
	assert.EqualError(t, err, `mqueue: topic "order.paid" on connection main: partitions: must be at least 1`)

	_, err = c.CreateTopicSpecSQL(spec)
	assert.ErrorIs(t, err, mqueue.ErrUnsupported, "the memory driver has no SQL")
	_, err = c.CreateTopicSpecSQL(mqueue.TopicSpec{Name: "order.paid"})
	assert.EqualError(t, err, `mqueue: topic "order.paid" on connection main: partitions: must be at least 1`, "the spec is checked first")
}
