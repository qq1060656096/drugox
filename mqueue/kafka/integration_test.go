//go:build integration

package kafka

import (
	"context"
	"maps"
	"regexp"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/qq1060656096/drugox/internal/testutil"
)

// suiteName 匹配一致性测试建的 topic 和消费组：名字以用例的随机前缀 t<8 位十六进制>- 开头。
var suiteName = regexp.MustCompile(`^t[0-9a-f]{8}-`)

// kafkaBackend 是 DRUGOX_TEST_KAFKA_BROKERS 指向的 Kafka（2.4 及以上，建 topic 时副本数用 broker 的默认值），
// 消费组 rebalance 比 kfake 慢，等得久一些。没有设置这个环境变量时跳过。测试结束后删掉这次测试建的 topic 和消费组。
var kafkaBackend = testBackend{
	name:    "kafka",
	brokers: func(t *testing.T) []string { return testutil.KafkaBrokers(t) },
	timeout: time.Minute,
	setup:   cleanupSuite,
}

// 集成测试时一致性测试也在真的 Kafka 上跑一遍。
func init() { testBackends = append(testBackends, kafkaBackend) }

// cleanupSuite 记下现有的 topic 和消费组，测试结束后删掉新出现的、名字像一致性测试建的。
func cleanupSuite(t *testing.T) {
	cl, err := kgo.NewClient(kgo.SeedBrokers(testutil.KafkaBrokers(t)...))
	require.NoError(t, err)
	adm := kadm.NewClient(cl)
	names := func(ctx context.Context) (topics, groups []string) {
		md, err := topicMetadata(ctx, cl) // 不用 adm.ListTopics：它用缓存的元数据，看不到刚建的 topic
		require.NoError(t, err, "list topics")
		gs, err := adm.ListGroups(ctx)
		require.NoError(t, err, "list groups")
		return slices.Collect(maps.Keys(md)), gs.Groups()
	}
	beforeTopics, beforeGroups := names(t.Context())
	created := func(now, before []string) []string {
		var out []string
		for _, n := range now {
			if suiteName.MatchString(n) && !slices.Contains(before, n) {
				out = append(out, n)
			}
		}
		return out
	}
	t.Cleanup(func() {
		defer cl.Close()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		topics, groups := names(ctx)
		gs, ts := created(groups, beforeGroups), created(topics, beforeTopics)
		t.Logf("delete %d topics and %d consumer groups created by the test", len(ts), len(gs))
		if len(gs) > 0 {
			resp, err := adm.DeleteGroups(ctx, gs...)
			if assert.NoError(t, err, "delete groups") {
				assert.NoError(t, resp.Error(), "delete groups")
			}
		}
		if len(ts) > 0 {
			resp, err := adm.DeleteTopics(ctx, ts...)
			if assert.NoError(t, err, "delete topics") {
				assert.NoError(t, resp.Error(), "delete topics")
			}
		}
	})
}
