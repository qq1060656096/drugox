package webhook

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/app"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 单元测试用 SQLite 代替 Kafka，不依赖外部服务
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
)

// wiringConfig 是装配测试的配置：tenant 段同 config/config.yaml；queue 段的 events 连接和 config/config.yaml 里的
// 名字、topic、消费组都一样，只是后端从 Kafka 换成 dir 里的 SQLite（换后端只改 connection 块，生产者也就没有 Kafka 的参数）。
// 模块的数据不在租户库里，这里不用配 business 分组。
const wiringConfig = `app: {name: webhooktest, env: test}
http: {addr: "127.0.0.1:0", shutdown_timeout: 5s}
log:
  level: error
  outputs: [{driver: console, stream: stderr}]
lang: {source_language: en, default_language: en, languages: [en, zh-CN]}
tenant: {resolvers: [header], required: true, header: x-tenant-id}
database:
  default:
    default:
      driver: sqlite
      dsn: "%s/app.db?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
queue:
  - name: events
    connection: {driver: database, database_group: default, database_connection: default, poll_interval: 50ms}
    topics:
      - {name: webhook.received, partitions: 3, retention: 168h}
      - {name: webhook.process.dlq, partitions: 1, retention: 720h}
    producers:
      - {name: webhook, delivery_timeout: 5s}
    consumers:
      - group_id: webhook.process
        topics: [webhook.received]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 0s
        handle_timeout: 30s
        attempts: 5
        backoff: 1s
        on_exhausted: dead_letter
        dead_letter_topic: webhook.process.dlq
        dead_letter_group_id: webhook.process.dead-letter
`

// TestModuleWiring 用 SQLite 上的数据库队列启动只有本模块的应用：模块注册的消费组和配置对得上，
// 按部署顺序建表、建 topic 和消费组后，POST /webhooks/{source} 收到的两个请求由消费组 webhook.process 处理完：
// 合法的 JSON 处理成功，不是 JSON 的不重试，直接进死信，死信上带着发送时请求的租户。
func TestModuleWiring(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	dir := t.TempDir()
	configFile := filepath.Join(dir, "config.yaml")
	require.NoError(t, os.WriteFile(configFile, fmt.Appendf(nil, wiringConfig, filepath.ToSlash(dir)), 0o600))

	// app.New 创建队列时调用 Consumers 注册消费组，并对照配置：名字对不上时这里失败
	a, err := app.New(app.Options{
		Modules:    []app.Module{Module()},
		ConfigFile: configFile,
		EnvFile:    filepath.Join(dir, "none.env"),
		LookupEnv:  func(string) (string, bool) { return "", false },
	})
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, a.Shutdown(ctx))
	})

	// 部署顺序：建队列的表（只有数据库后端要）、建 topic、建消费组
	schema, err := database.Schema("sqlite")
	require.NoError(t, err)
	migrations := fstest.MapFS{"default/000001_20261215_create_mqueue_tables.mqueue.sqlite.sql": {Data: []byte(schema)}}
	require.NoError(t, mmigrate.New(a.DB, migrations, mmigrate.WithLogger(slog.New(slog.DiscardHandler))).Up(ctx, mmigrate.Filter{}))
	conn := a.Queue.MustConnection(queueConnection)
	for _, topic := range []string{topicReceived, "webhook.process.dlq"} {
		_, err := conn.CreateTopic(ctx, topic)
		require.NoError(t, err, topic)
	}
	_, err = conn.CreateGroup(ctx, groupProcess)
	require.NoError(t, err)

	require.NoError(t, a.Boot(ctx))
	for _, body := range []string{`{"action":"opened"}`, "a=1"} {
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/webhooks/github", strings.NewReader(body))
		req.Header.Set("x-tenant-id", "1")
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	}

	// 和 queue consumer run --all 一样运行所有消费组，等积压处理完、死信里有一条后停止
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- a.Queue.Run(runCtx) }()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		lags, err := conn.Lag(ctx, groupProcess)
		require.NoError(c, err)
		var lag int64
		for _, l := range lags {
			lag += l.Lag
		}
		assert.Zero(c, lag, "messages still to handle")
		pending, err := conn.DeadLetterPending(ctx, groupProcess)
		require.NoError(c, err)
		var dead int64
		for _, p := range pending {
			dead += p.Pending
		}
		assert.EqualValues(c, 1, dead, "dead letters")
	}, 20*time.Second, 50*time.Millisecond)
	stop()
	require.NoError(t, <-done)

	dead, err := conn.DeadLetters(ctx, groupProcess, mqueue.DeadLetterFilter{})
	require.NoError(t, err)
	require.Len(t, dead, 1)
	assert.Equal(t, "github", dead[0].Message.Key)
	assert.Equal(t, "a=1", string(dead[0].Message.Value))
	assert.Equal(t, 1, dead[0].Attempts, "a permanent error is not retried")
	assert.Equal(t, "webhook: body is not valid json", dead[0].Error)
	assert.Equal(t, "1", dead[0].Tenant, "the message carries the tenant of the request")
}
