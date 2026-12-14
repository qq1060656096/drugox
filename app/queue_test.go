package app

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kfake"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
	_ "github.com/qq1060656096/drugox/mqueue/kafka"
)

// queueConfig 返回 database 和 queue 段：队列用 database 驱动，存在临时目录里的 SQLite 数据库（分组 queue）。
// 声明了业务 topic orders，消费者 order_mail 带一档重试 topic，不要死信。
func queueConfig(t *testing.T) string {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
	return fmt.Sprintf(`database:
  queue:
    default: {driver: sqlite, dsn: %q}
queue:
  connections:
    default: {driver: database, group: queue, poll_interval: 20ms, heartbeat_interval: 50ms}
  topics:
    orders:                {connection: default, partitions: 2, retention: 168h}
    order_mail_retry_90m:  {connection: default, partitions: 1, retention: 0}
  consumers:
    default: {start: earliest, session_timeout: 2s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}
    order_mail:
      retry: [{delay: 90m, topic: order_mail_retry_90m}]
      dead_letter_topic: ""
`, dsn)
}

// queueMigrations 返回建队列表的迁移目录，放在 queueConfig 的 queue 分组里。
func queueMigrations(t *testing.T) fstest.MapFS {
	t.Helper()
	schema, err := database.Schema("sqlite")
	require.NoError(t, err)
	return migrations(map[string]string{"queue/000001_20261212_create_mqueue_tables.mqueue.sqlite.sql": schema})
}

// orderModule 返回带消费者 order_mail 的模块，处理过的消息内容写进 handled。
func orderModule(handled chan<- string) Module {
	return Module{
		Name: "order",
		Consumers: func(*App) []mqueue.Consumer {
			return []mqueue.Consumer{{
				Name:   "order_mail",
				Topics: []string{"orders"},
				Handler: func(_ context.Context, msg mqueue.Message) error {
					handled <- string(msg.Value)
					return nil
				},
			}}
		},
	}
}

func TestNewQueue(t *testing.T) {
	noop := func(context.Context, mqueue.Message) error { return nil }
	consumers := func(names ...string) func(*App) []mqueue.Consumer {
		return func(*App) []mqueue.Consumer {
			var cs []mqueue.Consumer
			for _, n := range names {
				cs = append(cs, mqueue.Consumer{Name: n, Topics: []string{"orders"}, Handler: noop})
			}
			return cs
		}
	}

	t.Run("not configured", func(t *testing.T) {
		a := newTestApp(t, "", Module{Name: "order"})
		assert.Nil(t, a.Queue)
	})

	t.Run("configured", func(t *testing.T) {
		a := newTestApp(t, queueConfig(t), orderModule(make(chan string)))
		require.NotNil(t, a.Queue)
		assert.Equal(t, []string{"order_mail"}, a.Queue.Consumers())
		_, err := a.Queue.Topic("orders")
		assert.NoError(t, err)
		_, err = a.Queue.Topic("order_mail_retry_90m")
		assert.ErrorIs(t, err, mqueue.ErrReservedTopic)
	})

	newApp := func(t *testing.T, extra string, modules ...Module) error {
		t.Helper()
		cfg, env := writeConfig(t, baseConfig(t)+extra)
		a, err := New(Options{ConfigFile: cfg, EnvFile: env, Modules: modules, LookupEnv: noEnv})
		if err == nil {
			cleanupShutdown(t, a)
		}
		return err
	}

	t.Run("consumers without queue section", func(t *testing.T) {
		err := newApp(t, sqliteDatabase(t), Module{Name: "user"}, orderModule(make(chan string)))
		assert.EqualError(t, err, "app: module order has consumers, but the queue section is not configured")
	})

	t.Run("consumer defined by two modules", func(t *testing.T) {
		err := newApp(t, queueConfig(t),
			Module{Name: "order", Consumers: consumers("order_mail")},
			Module{Name: "mail", Consumers: consumers("order_mail")})
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, `consumer "order_mail" of module mail is already defined by module order`)
	})

	t.Run("consumer not in config", func(t *testing.T) {
		err := newApp(t, queueConfig(t), Module{Name: "order", Consumers: consumers("order_mail", "order_stats")})
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, "order_stats")
	})

	t.Run("config in consumers not registered", func(t *testing.T) {
		err := newApp(t, queueConfig(t))
		require.ErrorIs(t, err, mqueue.ErrInvalidConsumer)
		assert.ErrorContains(t, err, "order_mail")
	})

	t.Run("invalid queue section with other errors", func(t *testing.T) {
		err := newApp(t, "orders: {a: 1}\nqueue:\n  topics:\n    orders: {connection: default}\n")
		require.ErrorIs(t, err, ErrUnknownSection)
		assert.ErrorContains(t, err, "queue.topics.orders.partitions")
	})

	t.Run("queue is a core section", func(t *testing.T) {
		err := newApp(t, "", Module{Name: "queue"})
		require.ErrorIs(t, err, ErrInvalidModule)
		assert.ErrorContains(t, err, `name "queue" is a core config section`)
	})
}

func TestQueueCommands(t *testing.T) {
	cfg, _ := writeConfig(t, baseConfig(t)+queueConfig(t))
	handled := make(chan string, 10)
	opts := Options{Modules: []Module{orderModule(handled)}, Migrations: queueMigrations(t), ConfigFile: cfg}
	run := func(t *testing.T, ctx context.Context, args ...string) (string, string, error) {
		t.Helper()
		return executeOptions(t, ctx, opts, args...)
	}

	// 表还没建
	_, _, err := run(t, testContext(t), "queue", "topic", "list")
	require.ErrorContains(t, err, "table mqueue_partitions does not exist")

	// consumer list 不读后端，表没建也能列出
	out, errOut, err := run(t, testContext(t), "queue", "consumer", "list")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"NAME        CONNECTION  TOPICS  RETRY                       DEAD_LETTER\n"+
		"order_mail  default     orders  1h30m:order_mail_retry_90m  -\n", out)
	assert.Empty(t, errOut)

	_, _, err = run(t, testContext(t), "migrate", "up")
	require.NoError(t, err)
	out, errOut, err = run(t, testContext(t), "queue", "topic", "list")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"NAME                  CONNECTION  ROLE   CONSUMER    PARTITIONS  RETENTION  STATUS\n"+
		"order_mail_retry_90m  default     retry  order_mail  1           forever    missing\n"+
		"orders                default     topic  -           2           168h       missing\n", out)
	assert.Empty(t, errOut)

	// topic 没建时消费者不启动
	_, _, err = run(t, testContext(t), "queue", "consumer", "run", "--all")
	require.ErrorIs(t, err, mqueue.ErrTopicMismatch)

	const created = "" +
		"NAME                  CONNECTION  ROLE   CONSUMER    PARTITIONS  RETENTION  STATUS\n" +
		"order_mail_retry_90m  default     retry  order_mail  1           forever    ok\n" +
		"orders                default     topic  -           2           168h       ok\n"
	out, errOut, err = run(t, testContext(t), "queue", "topic", "create", "--all")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"created topic order_mail_retry_90m on connection default, partitions: 1\n"+
		"created topic orders on connection default, partitions: 2\n"+created, out)
	assert.Empty(t, errOut)
	out, _, err = run(t, testContext(t), "queue", "topic", "create", "--all")
	require.NoError(t, err, "creating again skips the existing topics")
	assert.Equal(t, created, out, "nothing was created")

	out, _, err = run(t, testContext(t), "queue", "consumer", "lag")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"CONSUMER    TOPIC                 PARTITION  COMMITTED  LAG\n"+
		"order_mail  order_mail_retry_90m  0          -          0\n"+
		"order_mail  orders                0          -          0\n"+
		"order_mail  orders                1          -          0\n", out)

	// 用另一个 App 发送消息：key 相同，写到同一个分区
	sender, err := New(Options{ConfigFile: cfg, EnvFile: filepath.Join(t.TempDir(), "none.env"),
		Modules: []Module{orderModule(handled)}, LookupEnv: noEnv})
	require.NoError(t, err)
	cleanupShutdown(t, sender)
	for _, v := range []string{"a", "b", "c"} {
		_, err := sender.Queue.MustTopic("orders").Publish(testContext(t), mqueue.Message{Key: "order:1", Value: []byte(v)})
		require.NoError(t, err)
	}
	out, _, err = run(t, testContext(t), "queue", "consumer", "lag", "order_mail")
	require.NoError(t, err)
	assert.Regexp(t, `order_mail  orders                \d          -          3\n`, out, "three messages wait on one partition")

	// 用 --all 运行所有消费者，处理完 3 条后停止（按名字运行的见 TestDeadLetterCommands）
	ctx, cancel := context.WithCancel(testContext(t))
	done := make(chan error, 1)
	go func() {
		_, _, err := run(t, ctx, "queue", "consumer", "run", "--all")
		done <- err
	}()
	var got []string
	for len(got) < 3 {
		select {
		case v := <-handled:
			got = append(got, v)
		case err := <-done:
			cancel()
			t.Fatalf("queue consumer run returned before handling the messages: %v", err)
		case <-time.After(10 * time.Second):
			cancel()
			t.Fatal("messages not handled")
		}
	}
	assert.Equal(t, []string{"a", "b", "c"}, got, "messages with the same key are handled in order")
	cancel()
	require.NoError(t, <-done, "queue consumer run stops without error")

	out, _, err = run(t, testContext(t), "queue", "consumer", "lag")
	require.NoError(t, err)
	assert.Regexp(t, `order_mail  orders                \d          2          0\n`, out, "the partition is committed up to the last message")

	_, _, err = run(t, testContext(t), "queue", "consumer", "lag", "unknown")
	assert.ErrorIs(t, err, mqueue.ErrConsumerNotFound)
	_, _, err = run(t, testContext(t), "queue", "consumer", "run", "unknown")
	assert.ErrorIs(t, err, mqueue.ErrConsumerNotFound)
}

func TestModuleListConsumers(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml") // module list 不读配置
	out, _, err := execute(t, testContext(t), []Module{orderModule(nil)}, "module", "list", "--config", missing)
	require.NoError(t, err)
	assert.Equal(t, ""+
		"NAME   REQUIRES  PROVIDES   COMMANDS\n"+
		"order  -         consumers  -\n", out)
}

func TestQueueCommandErrors(t *testing.T) {
	t.Run("queue section not configured", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t))
		for _, args := range [][]string{{"topic", "list"}, {"topic", "create", "--all"}, {"topic", "create", "orders"}, {"consumer", "list"}, {"consumer", "lag"}, {"consumer", "run", "--all"}} {
			_, _, err := executeOptions(t, testContext(t), Options{ConfigFile: cfg}, append([]string{"queue"}, args...)...)
			assert.ErrorIs(t, err, errQueueNotConfigured, args)
		}
	})

	t.Run("no consumers", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+
			"database:\n  queue:\n    default: {driver: sqlite, dsn: \""+filepath.Join(t.TempDir(), "q.db")+
			"?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL\"}\n"+
			"queue:\n  connections:\n    default: {driver: database, group: queue}\n"+
			"  topics:\n    orders: {connection: default, partitions: 1, retention: 0}\n"+
			"  consumers:\n    default: {start: earliest, session_timeout: 2s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}\n")
		opts := Options{ConfigFile: cfg}
		for _, sub := range []string{"list", "lag"} {
			out, errOut, err := executeOptions(t, testContext(t), opts, "queue", "consumer", sub)
			require.NoError(t, err, sub)
			assert.Empty(t, out, sub)
			assert.Equal(t, "no consumers registered\n", errOut, sub)
		}

		_, _, err := executeOptions(t, testContext(t), opts, "queue", "consumer", "run", "--all")
		assert.EqualError(t, err, "app: no consumers registered, modules return them from Consumers")
	})

	t.Run("run needs consumer names or --all", func(t *testing.T) {
		// 参数不对时不创建应用，所以配置文件不存在也是参数的错误
		opts := Options{ConfigFile: filepath.Join(t.TempDir(), "missing.yaml")}
		_, _, err := executeOptions(t, testContext(t), opts, "queue", "consumer", "run")
		assert.EqualError(t, err, "app: say which consumers to run with their names or --all")
		_, _, err = executeOptions(t, testContext(t), opts, "queue", "consumer", "run", "--all", "order_mail")
		assert.EqualError(t, err, "app: --all and consumer names cannot be used together")
	})

	t.Run("no topics declared", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+"queue:\n  consumers:\n    default: {start: earliest, session_timeout: 2s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}\n")
		for _, args := range [][]string{{"list"}, {"create", "--all"}} {
			out, errOut, err := executeOptions(t, testContext(t), Options{ConfigFile: cfg}, append([]string{"queue", "topic"}, args...)...)
			require.NoError(t, err, args)
			assert.Empty(t, out, args)
			assert.Equal(t, "no topics declared\n", errOut, args)
		}
	})

	t.Run("topic create needs topic names or --all", func(t *testing.T) {
		// 参数不对时不创建应用，所以配置文件不存在也是参数的错误
		opts := Options{ConfigFile: filepath.Join(t.TempDir(), "missing.yaml")}
		for _, tc := range []struct {
			args []string
			want string
		}{
			{nil, "app: say which topics to create with their names or --all"},
			{[]string{"--all", "orders"}, "app: --all and topic names cannot be used together"},
			{[]string{"--all", "--partitions", "3"}, "app: --connection and --partitions describe one topic, give exactly one topic name"},
			{[]string{"orders", "payments", "--connection", "default"}, "app: --connection and --partitions describe one topic, give exactly one topic name"},
			{[]string{"orders", "--partitions", "0"}, "app: --partitions must be at least 1"},
		} {
			_, _, err := executeOptions(t, testContext(t), opts, append([]string{"queue", "topic", "create"}, tc.args...)...)
			assert.EqualError(t, err, tc.want, tc.args)
		}
	})
}

// TestQueueTopicCreateNamed 检查 queue topic create 按名字建 topic：声明过的按配置建，--connection、--partitions
// 必须和配置一致；没声明过的按 --connection、--partitions 建，并提醒把它加进配置。
func TestQueueTopicCreateNamed(t *testing.T) {
	cfg, _ := writeConfig(t, baseConfig(t)+queueConfig(t))
	opts := Options{Modules: []Module{orderModule(make(chan string, 1))}, Migrations: queueMigrations(t), ConfigFile: cfg}
	create := func(t *testing.T, args ...string) (string, string, error) {
		t.Helper()
		return executeOptions(t, testContext(t), opts, append([]string{"queue", "topic", "create"}, args...)...)
	}
	_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
	require.NoError(t, err)
	const orders = "" +
		"NAME    CONNECTION  ROLE   CONSUMER  PARTITIONS  RETENTION  STATUS\n" +
		"orders  default     topic  -         2           168h       ok\n"

	t.Run("declared topic must match the config", func(t *testing.T) {
		_, _, err := create(t, "orders", "--partitions", "6")
		assert.EqualError(t, err, "app: queue.topics.orders.partitions is 2, not 6")
		_, _, err = create(t, "orders", "--connection", "kafka", "--partitions", "2")
		assert.EqualError(t, err, "app: queue.topics.orders.connection is default, not kafka")
		_, _, err = create(t, "orders", "payments")
		assert.EqualError(t, err, `app: topic "payments" is not declared in queue.topics, give --partitions to create it before it is declared`)
		_, _, err = create(t, "payments", "--connection", "default")
		assert.ErrorContains(t, err, "give --partitions to create it", "connection without partitions")

		out, _, err := executeOptions(t, testContext(t), opts, "queue", "topic", "list")
		require.NoError(t, err)
		assert.NotContains(t, out, "ok", "nothing is created on error")
	})

	t.Run("declared topic", func(t *testing.T) {
		out, errOut, err := create(t, "orders", "orders")
		require.NoError(t, err)
		assert.Equal(t, "created topic orders on connection default, partitions: 2\n"+orders, out, "only the named topic")
		assert.Empty(t, errOut)

		out, _, err = create(t, "orders", "--connection", "default", "--partitions", "2")
		require.NoError(t, err, "flags equal to the config")
		assert.Equal(t, "topic orders already exists on connection default, partitions: 2\n"+orders, out)

		out, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "list")
		require.NoError(t, err)
		assert.Contains(t, out, "order_mail_retry_90m  default     retry  order_mail  1           forever    missing\n", "other topics are not created")
	})

	t.Run("topic that is not declared", func(t *testing.T) {
		const note = "topic payments is not declared in queue.topics: declare it with connection default and partitions 6 before the application uses it\n"
		out, errOut, err := create(t, "payments", "--partitions", "6")
		require.NoError(t, err, "the only connection in use is the default")
		assert.Equal(t, "created topic payments on connection default, partitions: 6\n", out)
		assert.Equal(t, note, errOut)

		out, errOut, err = create(t, "payments", "--connection", "default", "--partitions", "6")
		require.NoError(t, err)
		assert.Equal(t, "topic payments already exists on connection default, partitions: 6\n", out)
		assert.Equal(t, note, errOut)

		_, _, err = create(t, "payments", "--partitions", "3")
		assert.EqualError(t, err, "mqueue: topic payments already has 6 partitions on connection default, not 3: existing topics are not changed")

		_, _, err = create(t, "refunds", "--connection", "kafka", "--partitions", "3")
		require.ErrorIs(t, err, mqueue.ErrConnNotFound)
		assert.EqualError(t, err, `app: connection "kafka" is not in queue.connections`)
	})

	t.Run("first topic of a project", func(t *testing.T) {
		// 一个 topic 都还没声明：连接没有被用到，建的时候临时打开
		cfg, _ := writeConfig(t, baseConfig(t)+
			"database:\n  queue:\n    default: {driver: sqlite, dsn: \""+filepath.Join(t.TempDir(), "q.db")+
			"?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL\"}\n"+
			"queue:\n  connections:\n    default: {driver: database, group: queue}\n"+
			"  consumers:\n    default: {start: earliest, session_timeout: 2s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}\n")
		opts := Options{Migrations: queueMigrations(t), ConfigFile: cfg}
		_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
		require.NoError(t, err)
		for _, want := range []string{"created topic orders on connection default, partitions: 2\n", "topic orders already exists on connection default, partitions: 2\n"} {
			out, _, err := executeOptions(t, testContext(t), opts, "queue", "topic", "create", "orders", "--partitions", "2")
			require.NoError(t, err)
			assert.Equal(t, want, out)
		}
	})

	t.Run("chinese", func(t *testing.T) {
		useCLILang(t, "zh-CN")
		out, errOut, err := create(t, "refunds", "--partitions", "1")
		require.NoError(t, err)
		assert.Equal(t, "已在连接 default 上建出 topic refunds，分区数：1\n", out)
		assert.Equal(t, "topic refunds 没有在 queue.topics 里声明：应用使用它之前，按连接 default、分区数 1 声明它\n", errOut)
		_, _, err = create(t)
		assert.EqualError(t, err, "用 topic 名或 --all 写明要建哪些 topic")
	})
}

func TestRetention(t *testing.T) {
	for d, want := range map[time.Duration]string{
		0:                                   "forever",
		168 * time.Hour:                     "168h",
		90 * time.Minute:                    "1h30m",
		time.Minute:                         "1m",
		30 * time.Second:                    "30s",
		time.Hour + 30*time.Second:          "1h0m30s",
		1500 * time.Millisecond:             "1.5s",
		24*time.Hour + 500*time.Millisecond: "24h0m0.5s",
	} {
		assert.Equal(t, want, retention(d), d.String())
	}
}

func TestWriteConsumers(t *testing.T) {
	var out strings.Builder
	require.NoError(t, writeConsumers(&out, []mqueue.ConsumerInfo{{
		Name:       "order_mail",
		Connection: "default",
		Topics:     []string{"order_created", "order_paid"},
		Retry: []mqueue.RetryConfig{
			{Delay: 10 * time.Second, Topic: "order_mail_retry_10s"},
			{Delay: time.Hour, Topic: "order_mail_retry_1h"},
		},
		DeadLetterTopic: "order_mail_dlq",
	}, {
		Name:       "order_stats",
		Connection: "kafka",
		Topics:     []string{"order_created"},
	}}))
	assert.Equal(t, ""+
		"NAME         CONNECTION  TOPICS                    RETRY                                            DEAD_LETTER\n"+
		"order_mail   default     order_created,order_paid  10s:order_mail_retry_10s,1h:order_mail_retry_1h  order_mail_dlq\n"+
		"order_stats  kafka       order_created             -                                                -\n", out.String())
}

func TestWriteTopicsMismatch(t *testing.T) {
	var out strings.Builder
	require.NoError(t, writeTopics(&out, []mqueue.TopicInfo{{
		TopicSpec:  mqueue.TopicSpec{Name: "orders", Partitions: 12, Retention: time.Hour},
		Connection: "default",
		Role:       mqueue.RoleTopic,
		Status:     mqueue.TopicStatus{Name: "orders", Exists: true, Partitions: 6},
	}}))
	assert.Equal(t, ""+
		"NAME    CONNECTION  ROLE   CONSUMER  PARTITIONS  RETENTION  STATUS\n"+
		"orders  default     topic  -         12          1h         mismatch: 6 partitions\n", out.String())
}

// TestQueueTopicCreateSkipsUnsupported 检查 queue topic create 跳过不建 topic 的连接（没开 create_topics 的 kafka）：
// database 连接上的 topic 照样建，kafka 的 topic 由运维建好时成功，缺了时检查失败。
func TestQueueTopicCreateSkipsUnsupported(t *testing.T) {
	tests := []struct {
		name   string
		seeded bool // kafka 上的 topic events 已经建好
		status string
		err    error
	}{
		{name: "kafka topics created by the operators", seeded: true, status: "ok"},
		{name: "kafka topic missing", status: "missing", err: mqueue.ErrTopicMismatch},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			kfakeOpts := []kfake.Opt{kfake.NumBrokers(1)}
			if tt.seeded {
				kfakeOpts = append(kfakeOpts, kfake.SeedTopics(2, "events"))
			}
			c, err := kfake.NewCluster(kfakeOpts...)
			require.NoError(t, err)
			t.Cleanup(c.Close)

			dsn := filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
			cfg, _ := writeConfig(t, baseConfig(t)+fmt.Sprintf(`database:
  queue:
    default: {driver: sqlite, dsn: %q}
queue:
  connections:
    default: {driver: database, group: queue}
    kafka: {driver: kafka, brokers: %q}
  topics:
    orders: {connection: default, partitions: 1, retention: 168h}
    events: {connection: kafka, partitions: 2, retention: 168h}
  consumers:
    default: {start: earliest, session_timeout: 10s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}
`, dsn, strings.Join(c.ListenAddrs(), ",")))
			opts := Options{Migrations: queueMigrations(t), ConfigFile: cfg}
			_, _, err = executeOptions(t, testContext(t), opts, "migrate", "up")
			require.NoError(t, err)

			out, errOut, err := executeOptions(t, testContext(t), opts, "queue", "topic", "create", "--all")
			if tt.err != nil {
				require.ErrorIs(t, err, tt.err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, "created topic orders on connection default, partitions: 1\n"+
				"NAME    CONNECTION  ROLE   CONSUMER  PARTITIONS  RETENTION  STATUS\n"+
				"events  kafka       topic  -         2           168h       "+tt.status+"\n"+
				"orders  default     topic  -         1           168h       ok\n", out)
			assert.Equal(t, "skipped: mqueue: create topics on connection kafka: kafka topics are created by the operators, "+
				"set create_topics to true to create them in tests: mqueue: not supported by the driver\n", errOut)

			// 没声明的 topic：声明的 topic 用到两个连接，要写明建在哪个上；kafka 不建 topic，直接报错
			_, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "payments", "--partitions", "3")
			assert.EqualError(t, err, `app: topic "payments" is not declared in queue.topics, say which connection to create it on with --connection`)
			_, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "payments", "--connection", "kafka", "--partitions", "3")
			assert.ErrorIs(t, err, mqueue.ErrUnsupported)
			out, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "payments", "--connection", "default", "--partitions", "3")
			require.NoError(t, err)
			assert.Equal(t, "created topic payments on connection default, partitions: 3\n", out)
		})
	}
}
