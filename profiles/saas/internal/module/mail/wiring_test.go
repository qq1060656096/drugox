package mail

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
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 单元测试用 SQLite 代替 MySQL，不依赖外部服务
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
)

// wiringConfig 是装配测试的配置：tenant 段同 config/config.yaml；queue 段的 main 连接和 config/config.yaml 里的一样，
// 只是库换成 dir 里的 SQLite。模块的数据不在租户库里，这里不用配 business 分组。
const wiringConfig = `app: {name: mailtest, env: test}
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
  - name: main
    connection: {driver: database, database_group: default, database_connection: default, poll_interval: 50ms}
    topics:
      - {name: mail.send, partitions: 3, retention: 168h}
      - {name: mail.deliver.dlq, partitions: 1, retention: 720h}
    producers:
      - {name: mail, delivery_timeout: 5s}
    consumers:
      - group_id: mail.deliver
        topics: [mail.send]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 0s
        handle_timeout: 30s
        attempts: 5
        backoff: 10s
        on_exhausted: dead_letter
        dead_letter_topic: mail.deliver.dlq
        dead_letter_group_id: mail.deliver.dead-letter
`

// TestModuleWiring 用 SQLite 上的数据库队列启动只有本模块的应用：模块注册的消费组和配置对得上，
// 按部署顺序建表、建 topic 和消费组后，POST /mails 发送的邮件由消费组 mail.deliver 处理完。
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

	// 部署顺序：建队列的表（项目里是 migrations/default/ 里模块是 mqueue 的迁移）、建 topic、建消费组
	schema, err := database.Schema("sqlite")
	require.NoError(t, err)
	migrations := fstest.MapFS{"default/000001_20261215_create_mqueue_tables.mqueue.sqlite.sql": {Data: []byte(schema)}}
	require.NoError(t, mmigrate.New(a.DB, migrations, mmigrate.WithLogger(slog.New(slog.DiscardHandler))).Up(ctx, mmigrate.Filter{}))
	conn := a.Queue.MustConnection(queueConnection)
	for _, topic := range []string{topicSend, "mail.deliver.dlq"} {
		_, err := conn.CreateTopic(ctx, topic)
		require.NoError(t, err, topic)
	}
	_, err = conn.CreateGroup(ctx, groupDeliver)
	require.NoError(t, err)

	require.NoError(t, a.Boot(ctx))
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/mails", strings.NewReader(`{"to":"gopher@example.com","subject":"Hello"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-tenant-id", "1")
	rec := httptest.NewRecorder()
	a.Handler().ServeHTTP(rec, req)
	require.Equal(t, http.StatusAccepted, rec.Code, rec.Body.String())
	// 收件人是 key，按 murmur2 定分区，和 Kafka 一样
	want := fmt.Sprintf(`{"partition":%d,"offset":0}`, mqueue.KeyPartition("gopher@example.com", 3))
	assert.JSONEq(t, want, rec.Body.String())

	// 和 queue consumer run --all 一样运行所有消费组，等积压处理完后停止
	runCtx, stop := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- a.Queue.Run(runCtx) }()
	require.EventuallyWithT(t, func(c *assert.CollectT) {
		lags, err := conn.Lag(ctx, groupDeliver)
		require.NoError(c, err)
		var lag int64
		for _, l := range lags {
			lag += l.Lag
		}
		assert.Zero(c, lag, "messages still to handle")
	}, 20*time.Second, 50*time.Millisecond)
	stop()
	require.NoError(t, <-done)

	pending, err := conn.DeadLetterPending(ctx, groupDeliver)
	require.NoError(t, err)
	for _, p := range pending {
		assert.Zero(t, p.Pending, "no dead letters")
	}
}
