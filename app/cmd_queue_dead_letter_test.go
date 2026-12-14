package app

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mtenant"
)

// deadLetterConfig 返回 database 和 queue 段：消费者 order_mail 有一档 50ms 的重试 topic 和死信 topic，
// audit 只有死信 topic，没有重试。
func deadLetterConfig(t *testing.T) string {
	t.Helper()
	dsn := filepath.Join(t.TempDir(), "queue.db") + "?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
	return fmt.Sprintf(`database:
  queue:
    default: {driver: sqlite, dsn: %q}
queue:
  connections:
    default: {driver: database, group: queue, poll_interval: 20ms, heartbeat_interval: 50ms}
  topics:
    orders:            {connection: default, partitions: 2, retention: 168h}
    order_mail_retry:  {connection: default, partitions: 1, retention: 0}
    order_mail_dlq:    {connection: default, partitions: 1, retention: 720h}
    audit_dlq:         {connection: default, partitions: 1, retention: 720h}
  consumers:
    default: {start: earliest, session_timeout: 2s, handle_timeout: 5s, attempts: 1, backoff: 0s, commit_interval: 0s}
    order_mail:
      retry: [{delay: 50ms, topic: order_mail_retry}]
      dead_letter_topic: order_mail_dlq
    audit:
      dead_letter_topic: audit_dlq
`, dsn)
}

// failingModule 返回带消费者 order_mail 和 audit 的模块：order_mail 在 failing 为 true 时返回错误，
// 否则把消息内容写进 handled；audit 什么都不做。
func failingModule(failing *atomic.Bool, handled chan<- string) Module {
	return Module{
		Name: "order",
		Consumers: func(*App) []mqueue.Consumer {
			return []mqueue.Consumer{
				{Name: "order_mail", Topics: []string{"orders"}, Handler: func(_ context.Context, msg mqueue.Message) error {
					if failing.Load() {
						return errors.New("boom")
					}
					handled <- string(msg.Value)
					return nil
				}},
				{Name: "audit", Topics: []string{"orders"}, Handler: func(context.Context, mqueue.Message) error { return nil }},
			}
		},
	}
}

// timePattern 匹配 dead-letter show 显示的时间。
var timePattern = regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}\.\d{3}(Z|[+-]\d{2}:\d{2})`)

func TestDeadLetterCommands(t *testing.T) {
	cfg, _ := writeConfig(t, baseConfig(t)+deadLetterConfig(t))
	var failing atomic.Bool
	failing.Store(true)
	handled := make(chan string, 10)
	opts := Options{Modules: []Module{failingModule(&failing, handled)}, Migrations: queueMigrations(t), ConfigFile: cfg}
	run := func(t *testing.T, args ...string) (string, string, error) {
		t.Helper()
		return executeOptions(t, testContext(t), opts, append([]string{"queue", "dead-letter"}, args...)...)
	}
	_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
	require.NoError(t, err)
	_, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "--all")
	require.NoError(t, err)

	out, errOut, err := run(t, "list")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"CONSUMER    TOPIC           PARTITION  HANDLED  PENDING\n"+
		"audit       audit_dlq       0          -        0\n"+
		"order_mail  order_mail_dlq  0          -        0\n", out)
	assert.Empty(t, errOut)
	_, errOut, err = run(t, "show", "order_mail")
	require.NoError(t, err)
	assert.Equal(t, "no pending dead letters of order_mail\n", errOut)

	// 发 3 条 key 相同的消息，处理失败后按顺序进死信
	sender, err := New(Options{ConfigFile: cfg, EnvFile: filepath.Join(t.TempDir(), "none.env"),
		Modules: []Module{failingModule(&failing, handled)}, LookupEnv: noEnv})
	require.NoError(t, err)
	cleanupShutdown(t, sender)
	var first mqueue.PublishResult
	for i, v := range []string{"a", "b", "c"} {
		res, err := sender.Queue.MustTopic("orders").Publish(mtenant.WithID(testContext(t), "shop_1"), mqueue.Message{
			Key: "order:1", Value: []byte(v), Headers: []mqueue.Header{{Key: "trace", Value: []byte("t" + v)}},
		})
		require.NoError(t, err)
		if i == 0 {
			first = res[0]
		}
	}
	pending := func() int64 {
		lags, err := sender.Queue.DeadLetterLag(testContext(t), "order_mail")
		require.NoError(t, err)
		return lags[0].Lag
	}
	consume(t, opts, func() bool { return pending() == 3 })

	out, _, err = run(t, "list", "order_mail")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"CONSUMER    TOPIC           PARTITION  HANDLED  PENDING\n"+
		"order_mail  order_mail_dlq  0          -        3\n", out)

	out, errOut, err = run(t, "show", "order_mail", "--limit", "2")
	require.NoError(t, err)
	block := func(position, value string) string {
		return "order_mail_dlq partition 0 position " + position + "\n" +
			"  time:     TIME\n" +
			fmt.Sprintf("  origin:   orders partition %d position %s at TIME\n", first.Partition, originPosition(t, first.Position, position)) +
			"  attempts: 2\n" +
			"  error:    boom\n" +
			"  tenant:   shop_1\n" +
			"  key:      order:1\n" +
			"  header:   trace: t" + value + "\n" +
			"  value:    " + value + "\n"
	}
	assert.Equal(t, block("0", "a")+"\n"+block("1", "b"), timePattern.ReplaceAllString(out, "TIME"))
	assert.Equal(t, "showing 2 of 3 pending dead letters, use --limit to see more\n", errOut)

	_, _, err = run(t, "skip", "order_mail")
	assert.EqualError(t, err, "app: say how many dead letters to skip with --all or a positive --limit")
	_, _, err = run(t, "skip", "order_mail", "--all", "--limit", "1")
	assert.EqualError(t, err, "app: --all and --limit cannot be used together")
	out, _, err = run(t, "skip", "order_mail", "--limit", "1")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"skipped 1 dead letter of order_mail\n"+
		"PARTITION  COUNT  HANDLED\n"+
		"0          1      0\n", out)
	out, _, err = run(t, "show", "order_mail", "--partition", "0", "--position", "0")
	require.NoError(t, err)
	assert.Equal(t, block("0", "a"), timePattern.ReplaceAllString(out, "TIME"), "a skipped dead letter can still be shown")

	// 不失败了，重新处理剩下的 2 条，运行中的消费者过了重试的延迟后处理
	failing.Store(false)
	out, _, err = run(t, "replay", "order_mail", "--all")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"replayed 2 dead letters of order_mail to order_mail_retry\n"+
		"PARTITION  COUNT  HANDLED\n"+
		"0          2      2\n", out)
	var got []string
	consume(t, opts, func() bool {
		for {
			select {
			case v := <-handled:
				got = append(got, v)
			default:
				return len(got) >= 2
			}
		}
	})
	assert.Equal(t, []string{"b", "c"}, got, "the skipped dead letter is not replayed")

	out, _, err = run(t, "list", "order_mail")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"CONSUMER    TOPIC           PARTITION  HANDLED  PENDING\n"+
		"order_mail  order_mail_dlq  0          2        0\n", out)
	out, errOut, err = run(t, "replay", "order_mail", "--all")
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Equal(t, "no pending dead letters of order_mail\n", errOut)
}

// consume 在后台运行消费者 order_mail，直到 done 返回 true 后停止。
func consume(t *testing.T, opts Options, done func() bool) {
	t.Helper()
	ctx, cancel := context.WithCancel(testContext(t))
	stopped := make(chan error, 1)
	go func() {
		_, _, err := executeOptions(t, ctx, opts, "queue", "consumer", "run", "order_mail")
		stopped <- err
	}()
	deadline := time.After(10 * time.Second)
	for !done() {
		select {
		case err := <-stopped:
			cancel()
			t.Fatalf("queue consumer run returned early: %v", err)
		case <-deadline:
			cancel()
			t.Fatal("consumer did not finish in time")
		case <-time.After(20 * time.Millisecond):
		}
	}
	cancel()
	require.NoError(t, <-stopped, "queue consumer run stops without error")
}

// originPosition 返回第 i 条（i 是 dead letter 的位置）消息在 orders 里的位置：3 条消息写在同一个分区，位置连续。
func originPosition(t *testing.T, first, i string) string {
	t.Helper()
	var a, b int
	_, err := fmt.Sscan(first, &a)
	require.NoError(t, err)
	_, err = fmt.Sscan(i, &b)
	require.NoError(t, err)
	return fmt.Sprint(a + b)
}

func TestDeadLetterCommandErrors(t *testing.T) {
	t.Run("queue section not configured", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t))
		for _, args := range [][]string{{"list"}, {"show", "x"}, {"replay", "x", "--all"}, {"skip", "x", "--all"}} {
			_, _, err := executeOptions(t, testContext(t), Options{ConfigFile: cfg}, append([]string{"queue", "dead-letter"}, args...)...)
			assert.ErrorIs(t, err, errQueueNotConfigured, args)
		}
	})

	cfg, _ := writeConfig(t, baseConfig(t)+deadLetterConfig(t))
	opts := Options{Modules: []Module{failingModule(new(atomic.Bool), make(chan string))}, Migrations: queueMigrations(t), ConfigFile: cfg}
	run := func(args ...string) error {
		_, _, err := executeOptions(t, testContext(t), opts, append([]string{"queue", "dead-letter"}, args...)...)
		return err
	}
	_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
	require.NoError(t, err)
	assert.ErrorIs(t, run("show", "audit"), mqueue.ErrTopicMismatch, "topics not created")
	_, _, err = executeOptions(t, testContext(t), opts, "queue", "topic", "create", "--all")
	require.NoError(t, err)

	assert.ErrorIs(t, run("show", "nope"), mqueue.ErrConsumerNotFound)
	assert.ErrorIs(t, run("list", "nope"), mqueue.ErrConsumerNotFound)
	assert.EqualError(t, run("show", "audit", "--position", "0"), "app: --position needs exactly one --partition")
	assert.ErrorIs(t, run("show", "audit", "--partition", "0", "--position", "0"), mqueue.ErrDeadLetterNotFound)
	assert.EqualError(t, run("replay", "audit", "--all"), "mqueue: consumer audit has no retry topic, replay moves dead letters "+
		"to its first retry topic: add one to queue.consumers.audit.retry")
	assert.EqualError(t, run("skip", "audit", "--all", "--partition", "1"), "mqueue: topic audit_dlq has no partition 1, it has 1")
	assert.Error(t, run("replay", "audit"), "needs --all or --limit")

	t.Run("no consumers with a dead letter topic", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+queueConfig(t))
		_, errOut, err := executeOptions(t, testContext(t), Options{Modules: []Module{orderModule(nil)}, ConfigFile: cfg},
			"queue", "dead-letter", "list")
		require.NoError(t, err)
		assert.Equal(t, "no consumers with a dead letter topic\n", errOut)
	})
}

func TestWriteDeadLetter(t *testing.T) {
	ts := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	var buf bytes.Buffer
	writeDeadLetter(&buf, "dlq", mqueue.DeadLetter{
		Partition: 1, Position: "7", Time: ts,
		Message: mqueue.Message{
			Value: []byte{0xff, 0x00}, Headers: []mqueue.Header{{Key: "empty"}},
			Topic: "orders", Partition: 0, Position: "3", Time: ts,
		},
		Attempts: 1, Error: "line one\nline two",
	})
	at := formatTime(ts)
	assert.Equal(t, ""+
		"dlq partition 1 position 7\n"+
		"  time:     "+at+"\n"+
		"  origin:   orders partition 0 position 3 at "+at+"\n"+
		"  attempts: 1\n"+
		"  error:    line one\n"+
		"            line two\n"+
		"  key:      (none)\n"+
		"  header:   empty: (none)\n"+
		"  value:    base64:/wA=\n", buf.String(), "no tenant, multi-line error, empty key and header, binary value")
}
