package kafka

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// testBackend 是跑驱动测试的一个 Kafka。
type testBackend struct {
	name string
	// brokers 返回一个用例用的 broker 地址。
	brokers func(t *testing.T) []string
	// timeout 是一致性测试等待消息的最长时间。
	timeout time.Duration
	// setup 在一致性测试开始前调用一次，可以为空，如登记测试结束后的清理。
	setup func(t *testing.T)
}

// fakeBackend 给每个用例起一个进程内的假 Kafka（franz-go 的 kfake），不需要外部服务。
var fakeBackend = testBackend{name: "kfake", brokers: func(t *testing.T) []string { return fakeCluster(t) }, timeout: 20 * time.Second}

// testBackends 是驱动测试要跑的 Kafka：默认只有 kfake，集成测试时加上 DRUGOX_TEST_KAFKA_BROKERS 指向的 Kafka。
var testBackends = []testBackend{fakeBackend}

// fakeCluster 启动一个单 broker 的 kfake，测试结束时关闭，返回 broker 地址。
func fakeCluster(t *testing.T, opts ...kfake.Opt) []string {
	t.Helper()
	c, err := kfake.NewCluster(append([]kfake.Opt{kfake.NumBrokers(1)}, opts...)...)
	require.NoError(t, err, "start kfake")
	t.Cleanup(c.Close)
	return c.ListenAddrs()
}

// connOptions 返回连到 brokers 的 connection 块（不带 driver）。
func connOptions(brokers []string) map[string]any {
	return map[string]any{
		"bootstrap_servers": strings.Join(brokers, ","),
		"client_id":         "drugox-test",
		"security_protocol": "PLAINTEXT",
	}
}

// producerOpts 返回一个生产者的参数。
func producerOpts(acks string, idempotence bool) map[string]any {
	return map[string]any{"acks": acks, "enable_idempotence": idempotence, "compression_type": "none"}
}

// openConn 打开一个连到 brokers 的连接，上面有生产者 default（acks 是 all、幂等）、fast（acks 是 1）和
// short（同 default，delivery_timeout 只有 1 秒）；测试结束时关闭。
func openConn(t *testing.T, brokers []string) *conn {
	t.Helper()
	c, err := driver{}.Open(mqueue.DriverConfig{
		Name:    "main",
		Options: connOptions(brokers),
		Producers: []mqueue.ProducerSpec{
			{Name: "default", DeliveryTimeout: 10 * time.Second, Options: producerOpts("all", true)},
			{Name: "fast", DeliveryTimeout: 10 * time.Second, Options: producerOpts("1", false)},
			{Name: "short", DeliveryTimeout: time.Second, Options: producerOpts("all", true)},
		},
		Logger: slog.New(slog.DiscardHandler),
	})
	require.NoError(t, err, "open")
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	return c.(*conn)
}

func TestConformance(t *testing.T) {
	for _, b := range testBackends {
		t.Run(b.name, func(t *testing.T) {
			if b.setup != nil {
				b.setup(t)
			}
			mqueuetest.Run(t, mqueuetest.Backend{
				Driver:     Name,
				Connection: func(t *testing.T) map[string]any { return connOptions(b.brokers(t)) },
				Producer:   map[string]any{"acks": "all", "enable_idempotence": true, "compression_type": "zstd"},
				Timeout:    b.timeout,
			})
		})
	}
}
