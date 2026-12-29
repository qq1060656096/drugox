package kafka

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

// TestConsumeSkewed 检查积压都在一个分区、同一个 broker 上的另一个分区没有消息时，消费不会被空闲的分区拖慢，见 fetchMaxWait。
func TestConsumeSkewed(t *testing.T) {
	c := openConn(t, fakeCluster(t))
	createTopic(t, c, "orders", 2)
	recs := make([]mqueue.Record, 4*pollRecords) // 至少要拉取四次，每次之后这个分区都会暂停
	for i := range recs {
		recs[i] = mqueue.Record{Topic: "orders", Key: "k", Value: []byte("v")} // key 相同，都在一个分区
	}
	require.NoError(t, c.Send(testCtx(t), "default", recs))

	ctx, cancel := context.WithCancel(testCtx(t))
	defer cancel()
	start, n := time.Now(), 0
	require.NoError(t, c.Consume(ctx, mqueue.ConsumeOptions{
		GroupID: "g", Topics: []string{"orders"}, AutoOffsetReset: mqueue.OffsetEarliest,
		SessionTimeout: 10 * time.Second, RebalanceTimeout: time.Minute,
	}, func(ctx context.Context, cl mqueue.Claim) error {
		for {
			if _, err := cl.Next(ctx); err != nil {
				return nil
			}
			if n++; n == len(recs) { // 只有这一个分区有消息，不会同时改 n
				cancel()
			}
		}
	}))
	assert.Equal(t, len(recs), n)
	assert.Less(t, time.Since(start), 5*time.Second)
}
