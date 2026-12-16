package mqueue_test

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/internal/mqueuetest"
	"github.com/qq1060656096/drugox/mqueue"
)

// 示例用只给测试用的 memory 驱动，实际使用时 driver 写 kafka 或 database，配置从配置文件的 queue 段解码，
// 在 app 里由 a.Queue 提供。不用 app、只用公开 API 的完整程序见 database 包的示例。
func Example() {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	main := mqueuetest.MemoryConnection("main", "example")
	main.Topics = []mqueue.TopicConfig{
		mqueuetest.Topic("order.created", 6, 168*time.Hour),
		mqueuetest.Topic("order.inventory.dlq", 3, 720*time.Hour),
	}
	main.Producers = []mqueue.ProducerConfig{mqueuetest.Producer("order", nil)}
	main.Consumers = []mqueue.ConsumerConfig{
		mqueuetest.DeadLetter(mqueuetest.Group("order.inventory", "order.created"), "order.inventory.dlq"),
	}
	m, err := mqueue.New(mqueue.Config{main}, mqueue.Env{}, mqueue.WithLogger(discard))
	if err != nil {
		fmt.Println(err)
		return
	}
	defer m.Close()

	// 代码里总是先取连接
	q := m.MustConnection("main")
	// 处理函数只管处理一条消息；返回错误时按配置原地重试，再不行进死信
	q.MustConsumer("order.inventory", func(_ context.Context, msg mqueue.TopicMessage) error {
		if len(msg.Value) == 0 {
			return mqueue.Permanent(errors.New("empty order")) // 再试也没用，直接进死信
		}
		fmt.Printf("reserve stock for %s: %s (attempt %d)\n", msg.Key, msg.Value, msg.Attempt)
		cancel() // 示例处理完一条就停止
		return nil
	})
	if err := m.CheckConsumers(); err != nil { // 配置里的每个消费组都要注册
		fmt.Println(err)
		return
	}

	// 实际使用时 topic 由 queue topic create 或运维提前建好，mqueue 不自动建
	for _, t := range q.TopicSpecs() {
		if _, err := q.CreateTopic(ctx, t.Name); err != nil {
			fmt.Println(err)
			return
		}
	}

	res, err := q.MustProducer("order").Send(ctx, "order.created", mqueue.Message{Key: "A1001", Value: []byte(`{"id":"A1001"}`)})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println("sent to partition", res[0].Partition, "offset", res[0].Offset)

	// Run 一直运行到 ctx 结束（queue consumer run），停止时等正在处理的消息处理完并提交
	if err := m.Run(ctx); err != nil {
		fmt.Println(err)
	}
	// Output:
	// sent to partition 1 offset 0
	// reserve stock for A1001: {"id":"A1001"} (attempt 1)
}
