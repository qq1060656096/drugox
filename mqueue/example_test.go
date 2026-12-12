package mqueue_test

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// 示例用只给测试用的 memory 驱动，实际使用时换成 database 或 kafka 驱动，配置通常从配置文件的 queue 段解码。
func Example() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	forever := time.Duration(0)
	cfg := mqueue.Config{
		Connections: map[string]mqueue.ConnectionConfig{
			"default": {Driver: mqueuetest.MemoryDriver, Options: map[string]any{"store": "example"}},
		},
		Topics: map[string]mqueue.TopicConfig{
			"order_created": {Connection: "default", Partitions: 3, Retention: &forever},
		},
		Consumers: map[string]mqueue.ConsumerConfig{
			mqueue.DefaultConsumer: {
				Start:          ptr(mqueue.StartEarliest),
				SessionTimeout: ptr(45 * time.Second),
				HandleTimeout:  ptr(30 * time.Second),
				Attempts:       ptr(3),
				Backoff:        ptr(time.Second),
				CommitInterval: ptr(time.Second),
			},
			"order_send_email": {DeadLetterTopic: ptr("")},
		},
	}
	sendEmail := mqueue.Consumer{
		Name:   "order_send_email",
		Topics: []string{"order_created"},
		Handler: func(_ context.Context, msg mqueue.Message) error {
			fmt.Printf("%s %s %s\n", msg.Topic, msg.Key, msg.Value)
			cancel() // 示例处理完一条就停止
			return nil
		},
	}

	m, err := mqueue.New(cfg, mqueue.Env{}, []mqueue.Consumer{sendEmail}, mqueue.WithLogger(slog.New(slog.DiscardHandler)))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()
	// 实际使用时 topic 由运维（Kafka）或 queue topic create 命令（数据库）提前建好
	if err := m.CreateTopics(ctx); err != nil {
		fmt.Println(err)
		return
	}

	r, err := m.MustTopic("order_created").PublishJSON(ctx, "order:1001", map[string]int{"id": 1001})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("published to partition", r.Partition, "position", r.Position)
	// Run 一直运行到 ctx 结束，停止时等正在处理的消息处理完并提交
	if err := m.Run(ctx); err != nil {
		fmt.Println(err)
	}
	// Output:
	// published to partition 1 position 0
	// order_created order:1001 {"id":1001}
}
