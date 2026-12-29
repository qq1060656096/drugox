package database_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"

	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	_ "github.com/qq1060656096/drugox/mdb/sqlite" // 注册 sqlite 驱动
	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mqueue/database"
)

// exampleConfig 是示例的配置文件：消息存在 SQLite 文件里。队列要求 SQLite 用 WAL、有 busy timeout、
// synchronous 为 FULL，都写在 DSN 里。
const exampleConfig = `
database:
  queue:
    default:
      driver: sqlite
      dsn: "${QUEUE_DIR}/queue.db?_journal_mode=WAL&_busy_timeout=5000&_synchronous=FULL"
queue:
  - name: main
    connection:
      driver: database
      database_group: queue
      database_connection: default
      poll_interval: 50ms
    topics:
      - name: order.created
        partitions: 2
        retention: 168h
      - name: order.inventory.dlq
        partitions: 1
        retention: 720h
    producers:
      - name: order
        delivery_timeout: 5s
    consumers:
      - group_id: order.inventory
        topics: [order.created]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 5
        backoff: 1s
        on_exhausted: dead_letter
        dead_letter_topic: order.inventory.dlq
        dead_letter_group_id: order.inventory.dead-letter
`

// 不用 app 时自己解码配置，把 mdb 的连接交给 mqueue。示例只用公开的 API，可以照着写进自己的程序。
func Example() {
	dir, err := os.MkdirTemp("", "mqueue-example")
	if err != nil {
		fmt.Println(err)
		return
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(file, []byte(exampleConfig), 0o644); err != nil {
		fmt.Println(err)
		return
	}
	lookup := func(name string) (string, bool) {
		if name == "QUEUE_DIR" {
			return dir, true
		}
		return os.LookupEnv(name)
	}
	if err := run(file, lookup); err != nil {
		fmt.Println(err)
	}
	// Output:
	// sent to partition 1 offset 0
	// reserve stock for A1001: {"id":"A1001"}
}

// run 读配置文件 file，建队列的表、topic 和消费组，发一条消息，消费者处理完这一条后返回。
func run(file string, lookup func(string) (string, bool)) error {
	src, err := mconfig.Load(file, mconfig.WithLookupEnv(lookup))
	if err != nil {
		return err
	}
	var dbCfg mdb.Config
	if err := src.Decode("database", &dbCfg); err != nil {
		return err
	}
	var qCfg mqueue.Config
	if err := src.Decode("queue", &qCfg); err != nil {
		return err
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil)) // 示例不看日志
	dbs, err := mdb.New(context.Background(), dbCfg, mdb.WithLogger(quiet))
	if err != nil {
		return err
	}
	defer dbs.Close()

	// 队列的表：项目里用迁移建（见 Schema 的说明），示例直接执行
	conn, err := dbs.Conn("queue", "default")
	if err != nil {
		return err
	}
	db := conn.DB()
	schema, err := database.Schema(db.Name())
	if err != nil {
		return err
	}
	if err := db.Exec(schema).Error; err != nil {
		return err
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m, err := mqueue.New(qCfg, mqueue.Env{DB: dbs.Conn}, mqueue.WithLogger(quiet))
	if err != nil {
		return err
	}
	defer m.Close()

	q := m.MustConnection("main")
	// 处理函数返回错误时按配置原地重试，次数用完进死信；再试也没用的返回 Permanent，直接进死信
	q.MustConsumer("order.inventory", func(_ context.Context, msg mqueue.TopicMessage) error {
		if len(msg.Value) == 0 {
			return mqueue.Permanent(errors.New("empty order"))
		}
		fmt.Printf("reserve stock for %s: %s\n", msg.Key, msg.Value)
		cancel() // 示例处理完一条就停止
		return nil
	})
	if err := m.CheckConsumers(); err != nil { // 配置里的每个消费组都要注册
		return err
	}

	// 部署时由 queue topic create、queue consumer create 做，这里在代码里做
	for _, t := range q.TopicSpecs() {
		if _, err := q.CreateTopic(ctx, t.Name); err != nil {
			return err
		}
	}
	if _, _, err := q.CreateGroup(ctx, "order.inventory"); err != nil {
		return err
	}

	res, err := q.MustProducer("order").Send(ctx, "order.created", mqueue.Message{Key: "A1001", Value: []byte(`{"id":"A1001"}`)})
	if err != nil {
		return err
	}
	fmt.Println("sent to partition", res[0].Partition, "offset", res[0].Offset)
	return m.Run(ctx) // 一直运行到 ctx 结束
}
