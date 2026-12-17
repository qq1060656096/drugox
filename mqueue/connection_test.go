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

func TestCheckGroupSpec(t *testing.T) {
	_, c, _ := openMain(t, false)
	assert.NoError(t, c.CheckGroupSpec(mqueue.GroupSpec{GroupID: "order.refund", Topics: []string{"order.created", "order.refunded"},
		AutoOffsetReset: mqueue.OffsetLatest}), "topics need not be declared")
	assert.Equal(t, []string{
		`mqueue: consumer group "a/b" on connection main: group_id: invalid name "a/b", must not contain '/'`,
		`mqueue: consumer group "a/b" on connection main: topics: required, at least one topic`,
		`mqueue: consumer group "a/b" on connection main: auto_offset_reset: invalid value "", must be earliest or latest`,
	}, errorLines(c.CheckGroupSpec(mqueue.GroupSpec{GroupID: "a/b"})))
	assert.Equal(t, []string{
		`mqueue: consumer group "" on connection main: group_id: required`,
		`mqueue: consumer group "" on connection main: topics[1]: duplicate topic "order.created"`,
		`mqueue: consumer group "" on connection main: topics[2]: invalid name "x/y", must not contain '/'`,
		`mqueue: consumer group "" on connection main: auto_offset_reset: invalid value "newest", must be earliest or latest`,
	}, errorLines(c.CheckGroupSpec(mqueue.GroupSpec{Topics: []string{"order.created", "order.created", "x/y"}, AutoOffsetReset: "newest"})))
}

func TestCreateGroupSpec(t *testing.T) {
	_, c, _ := openMain(t, true)
	ctx := context.Background()
	spec := mqueue.GroupSpec{GroupID: "order.refund", Topics: []string{"order.created"}, AutoOffsetReset: mqueue.OffsetEarliest}

	n, err := c.CreateGroupSpec(ctx, spec)
	require.NoError(t, err)
	assert.Equal(t, 6, n, "a group that is not in the config gets a start offset on every partition")
	n, err = c.CreateGroupSpec(ctx, spec)
	require.NoError(t, err)
	assert.Zero(t, n, "partitions that have an offset are left as they are")

	dead := mqueue.GroupSpec{GroupID: "order.inventory.dead-letter", Topics: []string{"order.inventory.dlq"}, AutoOffsetReset: mqueue.OffsetEarliest}
	n, err = c.CreateGroupSpec(ctx, dead)
	require.NoError(t, err)
	assert.Equal(t, 3, n, "a dead letter group is a group on the dead letter topic")
	n, deadN, err := c.CreateGroup(ctx, "order.inventory")
	require.NoError(t, err)
	assert.Equal(t, 6, n)
	assert.Zero(t, deadN, "the dead letter group already has its offsets")

	_, _, err = c.CreateGroup(ctx, "order.refund")
	assert.ErrorIs(t, err, mqueue.ErrGroupNotFound, "CreateGroup still takes groups in the config only")
	_, err = c.CreateGroupSpec(ctx, mqueue.GroupSpec{GroupID: "order.refund", Topics: []string{"order.refunded"}, AutoOffsetReset: mqueue.OffsetLatest})
	assert.ErrorIs(t, err, mqueue.ErrTopicNotFound)
	_, err = c.CreateGroupSpec(ctx, mqueue.GroupSpec{GroupID: "order.refund", Topics: []string{"order.created"}})
	assert.EqualError(t, err, `mqueue: consumer group "order.refund" on connection main: auto_offset_reset: invalid value "", must be earliest or latest`)

	_, err = c.CreateGroupSpecSQL(spec)
	assert.ErrorIs(t, err, mqueue.ErrUnsupported, "the memory driver has no SQL")
	_, err = c.CreateGroupSpecSQL(mqueue.GroupSpec{GroupID: "order.refund"})
	assert.ErrorContains(t, err, "topics: required", "the spec is checked first")
}
