package app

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

	_ "github.com/qq1060656096/drugox/internal/mqueuetest" // 注册测试用的进程内驱动 memory
	"github.com/qq1060656096/drugox/mqueue"
)

// consumerYAML 返回 consumers 里的一项：各项都写上，extra 是 on_exhausted 和死信的那几行。
func consumerYAML(groupID, topic, extra string) string {
	return fmt.Sprintf(`      - group_id: %s
        topics: [%s]
        auto_offset_reset: earliest
        session_timeout: 10s
        auto_commit_interval: 0s
        handle_timeout: 5s
        attempts: 1
        backoff: 0s
%s`, groupID, topic, extra)
}

// queueConfig 返回 queue 段：两个 memory 驱动的连接，数据在名为 store、store 加 "-events" 的存储里。
// 连接 main 上有 order.created（2 个分区）和死信 topic，生产者 order，消费组 order.inventory（进死信）、
// order.statistics（丢弃）；连接 events 上也有一个 order.created，另有 audit.log 和消费组 audit。
func queueConfig(store string) string {
	return fmt.Sprintf(`queue:
  - name: main
    connection: {driver: memory, store: %q}
    topics:
      - {name: order.created, partitions: 2, retention: 168h}
      - {name: order.inventory.dlq, partitions: 1, retention: 720h}
    producers:
      - {name: order, delivery_timeout: 5s}
    consumers:
%s%s  - name: events
    connection: {driver: memory, store: %q}
    topics:
      - {name: order.created, partitions: 1, retention: 0s}
      - {name: audit.log, partitions: 1, retention: 24h}
    producers:
      - {name: audit, delivery_timeout: 5s}
    consumers:
%s`, store,
		consumerYAML("order.inventory", "order.created", `        on_exhausted: dead_letter
        dead_letter_topic: order.inventory.dlq
        dead_letter_group_id: order.inventory.dead-letter
`),
		consumerYAML("order.statistics", "order.created", "        on_exhausted: drop\n"),
		store+"-events",
		consumerYAML("audit", "audit.log", "        on_exhausted: drop\n"))
}

// newStore 返回一个没用过的 memory 存储名。
func newStore(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf("%s-%d", t.Name(), time.Now().UnixNano())
}

// noopHandler 是什么都不做的处理函数。
func noopHandler(context.Context, mqueue.TopicMessage) error { return nil }

// queueFixture 是队列命令的测试环境：一份配置、一个注册了全部消费组的模块。
// order.inventory 的处理函数在 failing 为 true 时返回错误，否则把消息放进 handled。
type queueFixture struct {
	opts    Options
	failing atomic.Bool
	booted  atomic.Bool
	handled chan mqueue.TopicMessage
}

// newQueueFixture 用 queueConfig 创建测试环境。
func newQueueFixture(t *testing.T) *queueFixture {
	t.Helper()
	f := &queueFixture{handled: make(chan mqueue.TopicMessage, 100)}
	cfg, env := writeConfig(t, baseConfig(t)+queueConfig(newStore(t)))
	f.opts = Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv, Modules: []Module{{
		Name: "order",
		Boot: func(context.Context, *App) error {
			f.booted.Store(true)
			return nil
		},
		Consumers: func(*App) []Consumer {
			return []Consumer{
				{Connection: "main", GroupID: "order.inventory", Handler: f.reserve},
				{Connection: "main", GroupID: "order.statistics", Handler: noopHandler},
				{Connection: "events", GroupID: "audit", Handler: noopHandler},
			}
		},
	}}}
	return f
}

// reserve 是 order.inventory 的处理函数。
func (f *queueFixture) reserve(_ context.Context, msg mqueue.TopicMessage) error {
	if !f.booted.Load() {
		return errors.New("handler called before Boot")
	}
	if f.failing.Load() && !strings.HasPrefix(string(msg.Value), "ok") {
		return fmt.Errorf("cannot reserve %s", msg.Value)
	}
	f.handled <- msg
	return nil
}

// run 执行 queue 的一个子命令。
func (f *queueFixture) run(t *testing.T, args ...string) (stdout, stderr string, err error) {
	t.Helper()
	return executeOptions(t, testContext(t), f.opts, append([]string{"queue"}, args...)...)
}

// mustRun 同 run，命令出错时让测试失败。
func (f *queueFixture) mustRun(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()
	stdout, stderr, err := f.run(t, args...)
	require.NoError(t, err)
	return stdout, stderr
}

// send 用连接 main 的生产者 order 把 values 发到 order.created，都用同一个 key，所以在同一个分区里按顺序处理。
func (f *queueFixture) send(t *testing.T, values ...string) []mqueue.SendResult {
	t.Helper()
	a, err := New(t.Context(), f.opts)
	require.NoError(t, err)
	cleanupShutdown(t, a)
	msgs := make([]mqueue.Message, len(values))
	for i, v := range values {
		msgs[i] = mqueue.Message{Key: "A1001", Value: []byte(v), Headers: map[string]string{"trace-id": "t" + v}}
	}
	res, err := a.Queue.MustConnection("main").MustProducer("order").Send(testContext(t), "order.created", msgs...)
	require.NoError(t, err)
	return res
}

// consume 在后台执行 queue consumer run args，返回的 stop 停止它并检查命令正常结束。
func (f *queueFixture) consume(t *testing.T, args ...string) (stop func()) {
	t.Helper()
	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan error, 1)
	go func() {
		_, _, err := executeOptions(t, ctx, f.opts, append([]string{"queue", "consumer", "run"}, args...)...)
		done <- err
	}()
	stopped := false
	stop = func() {
		if stopped {
			return
		}
		stopped = true
		cancel()
		select {
		case err := <-done:
			assert.NoError(t, err)
		case <-time.After(10 * time.Second):
			t.Error("queue consumer run did not return")
		}
	}
	t.Cleanup(stop)
	return stop
}

// receive 等 order.inventory 的处理函数成功处理一条消息，返回它的内容。
func (f *queueFixture) receive(t *testing.T) mqueue.TopicMessage {
	t.Helper()
	select {
	case msg := <-f.handled:
		return msg
	case <-time.After(10 * time.Second):
		require.FailNow(t, "timed out waiting for a message")
		return mqueue.TopicMessage{}
	}
}

// table 把命令输出的表格拆成一行一行的格子。
func table(out string) [][]string {
	var rows [][]string
	for line := range strings.SplitSeq(strings.TrimRight(out, "\n"), "\n") {
		rows = append(rows, strings.Fields(line))
	}
	return rows
}

func TestNewQueue(t *testing.T) {
	// register 返回一个模块，消费者是 groups 里的各个 <连接>/<消费组>。
	register := func(groups ...string) Module {
		return Module{Name: "order", Consumers: func(*App) []Consumer {
			cs := make([]Consumer, len(groups))
			for i, g := range groups {
				conn, id, _ := strings.Cut(g, "/")
				cs[i] = Consumer{Connection: conn, GroupID: id, Handler: noopHandler}
			}
			return cs
		}}
	}
	all := []string{"main/order.inventory", "main/order.statistics", "events/audit"}
	newApp := func(t *testing.T, extra string, modules ...Module) (*App, error) {
		t.Helper()
		cfg, env := writeConfig(t, baseConfig(t)+extra)
		a, err := New(t.Context(), Options{ConfigFile: cfg, EnvFile: env, Modules: modules, LookupEnv: noEnv})
		if err == nil {
			cleanupShutdown(t, a)
		}
		return a, err
	}

	t.Run("not configured", func(t *testing.T) {
		a := newTestApp(t, "", Module{Name: "order"})
		assert.Nil(t, a.Queue)
	})

	t.Run("consumers without the queue section", func(t *testing.T) {
		_, err := newApp(t, "", register(all...))
		assert.EqualError(t, err, "app: module order registers consumers, but the queue section is not configured")
	})

	t.Run("configured", func(t *testing.T) {
		a, err := newApp(t, queueConfig(newStore(t)), register(all...))
		require.NoError(t, err)
		require.NotNil(t, a.Queue)
		var ids []string
		for _, c := range a.Queue.Consumers() {
			ids = append(ids, c.Connection().Name()+"/"+c.GroupID())
		}
		assert.Equal(t, all, ids)
		_, err = a.Queue.MustConnection("main").Producer("order")
		assert.NoError(t, err)
	})

	t.Run("consumers of several modules", func(t *testing.T) {
		audit := register("events/audit")
		audit.Name = "audit"
		_, err := newApp(t, queueConfig(newStore(t)), register(all[:2]...), audit)
		assert.NoError(t, err)
	})

	t.Run("a configured group without a consumer", func(t *testing.T) {
		_, err := newApp(t, queueConfig(newStore(t)), register("main/order.inventory"))
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, "queue[main].consumers[order.statistics] is configured, but no consumer is registered for it")
		assert.ErrorContains(t, err, "queue[events].consumers[audit] is configured", "all of them are reported at once")
	})

	t.Run("a consumer for a group that is not configured", func(t *testing.T) {
		_, err := newApp(t, queueConfig(newStore(t)), register(append([]string{"main/order.shipping"}, all...)...))
		require.ErrorIs(t, err, mqueue.ErrGroupNotFound)
		assert.ErrorContains(t, err, `app: module order: mqueue: consumer group not found: "order.shipping" is not in queue[main].consumers`)
		assert.NotContains(t, err.Error(), "no consumer is registered", "the consumers after a mistake are still registered")
	})

	t.Run("every mistake is reported at once", func(t *testing.T) {
		_, err := newApp(t, queueConfig(newStore(t)), register("kafka/order.inventory", "main/order.shipping", "main/order.statistics"))
		require.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
		require.ErrorIs(t, err, mqueue.ErrGroupNotFound)
		assert.ErrorContains(t, err, `app: module order: mqueue: connection not found: "kafka" is not in the queue section`)
		assert.ErrorContains(t, err, `"order.shipping" is not in queue[main].consumers`)
		assert.ErrorContains(t, err, "queue[main].consumers[order.inventory] is configured, but no consumer is registered for it")
		assert.ErrorContains(t, err, "queue[events].consumers[audit] is configured, but no consumer is registered for it")
	})

	t.Run("a nil handler", func(t *testing.T) {
		m := register(all...)
		consumers := m.Consumers
		m.Consumers = func(a *App) []Consumer {
			cs := consumers(a)
			cs[0].Handler = nil
			return cs
		}
		_, err := newApp(t, queueConfig(newStore(t)), m)
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, "app: module order: mqueue: invalid consumer: the handler of consumer group order.inventory on connection main is nil")
	})

	t.Run("a group registered twice", func(t *testing.T) {
		again := register("main/order.inventory")
		again.Name = "stock"
		_, err := newApp(t, queueConfig(newStore(t)), register(all...), again)
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, "app: module stock: ")
	})

	t.Run("a connection that is not configured", func(t *testing.T) {
		_, err := newApp(t, queueConfig(newStore(t)), register("kafka/order.inventory"))
		assert.ErrorIs(t, err, mqueue.ErrConnectionNotFound)
	})

	t.Run("invalid config reports every mistake", func(t *testing.T) {
		_, err := newApp(t, `queue:
  - name: main
    connection: {driver: memory, dsn: "x"}
    topics:
      - {name: order.created, partitions: 0}
    producers:
      - {name: order, acks: all}
    consumers:
      - group_id: order.inventory
        topics: [order.paid]
        auto_offset_reset: newest
        retries: 3
`)
		require.Error(t, err)
		for _, want := range []string{
			"queue[main].connection.store: required",
			"queue[main].connection.dsn: not supported by driver memory",
			"queue[main].topics[order.created].partitions: must be at least 1",
			"queue[main].topics[order.created].retention: required",
			"queue[main].producers[order].delivery_timeout: required",
			"queue[main].producers[order].acks: not supported by driver memory",
			"queue[main].consumers[order.inventory].retries: unknown key",
			`queue[main].consumers[order.inventory].topics[0]: topic "order.paid" is not declared in queue[main].topics`,
			`queue[main].consumers[order.inventory].auto_offset_reset: invalid value "newest"`,
			"queue[main].consumers[order.inventory].session_timeout: required",
			"queue[main].consumers[order.inventory].on_exhausted: required",
		} {
			assert.ErrorContains(t, err, want)
		}
	})

	t.Run("unknown driver", func(t *testing.T) {
		_, err := newApp(t, "queue:\n  - name: main\n    connection: {driver: rabbitmq}\n")
		assert.ErrorIs(t, err, mqueue.ErrUnknownDriver)
	})

	t.Run("starting does not connect to the backend", func(t *testing.T) {
		// 所有 topic 都还没建，New 照样成功：要用后端的操作在调用时才连
		a, err := newApp(t, queueConfig(newStore(t)), register(all...))
		require.NoError(t, err)
		infos, err := a.Queue.MustConnection("main").Topics(testContext(t))
		require.NoError(t, err)
		assert.False(t, infos[0].Status.Exists)
	})
}
