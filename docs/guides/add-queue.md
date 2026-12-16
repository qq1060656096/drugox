# 给已有的模块加消息队列

简体中文 | [English](add-queue.en.md)

命令在生成项目的根目录运行。改代码的地方只列出要加的内容，其余保持生成时的样子。

新模块直接用 `--with-queue`，见[开发业务模块](../../README.md#开发业务模块)。下面是给已经生成的模块自己加的做法，也能看清 `--with-queue` 做了哪些事；交给 AI 编程助手做见[让 AI 编程助手给已有的模块加功能](ai-assistant.md)。

例子：新建 product 后发一条消息到 topic `product.created`，消费组 `product.audit` 收到后写一行日志。按下面几步加。

生成项目时带上队列，再生成模块：

```bash
drugox new shop -m example.com/shop --queue database   # 或者 --queue kafka
cd shop
go tool drugox module new product
```

**1. 声明 topic、生产者和消费组。** 写在 `config/config.yaml` 的 `queue` 段、连接 `main` 下面，和 `connection:` 同一级：

```yaml
    topics:
      - name: product.created
        partitions: 1
        retention: 168h
    producers:
      - name: product                # 代码里用这个名字取生产者
        delivery_timeout: 5s
    consumers:
      - group_id: product.audit      # 每个消费组都要有模块在代码里注册处理函数
        topics: [product.created]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 3                  # 处理函数返回错误时一共处理 3 次
        backoff: 1s
        on_exhausted: drop           # 次数用完就丢弃；要留下来以后重放，用 dead_letter，见示例 queue
```

用 Kafka 时，生产者还要写 `acks`、`enable_idempotence`、`compression_type`，可以照着 `--example queue --queue kafka` 生成的配置写。

**2. 在 service 里留一个新建后的回调。** `internal/module/product/service/product.go`：

```go
type ProductService struct {
	uc *biz.ProductUsecase
	// Created 不为 nil 时在新建成功后调用；它返回错误时 CreateProduct 也返回错误，但记录已经保存了
	Created func(ctx context.Context, p Product) error
}

// CreateProduct 的最后几行改成：
	reply := &CreateProductReply{Product: toProduct(p)}
	if s.Created != nil {
		if err := s.Created(ctx, reply.Product); err != nil {
			return nil, err
		}
	}
	return reply, nil
```

**3. 在模块里发送和消费。** `internal/module/product/module.go`，要导入 `encoding/json`、`strconv` 和 `github.com/qq1060656096/drugox/mqueue`：

```go
		Boot: func(_ context.Context, a *app.App) error {
			// ……生成的代码，创建 svc 之后加：
			producer, err := a.Queue.MustConnection("main").Producer("product")
			if err != nil {
				return err
			}
			svc.Created = func(ctx context.Context, p service.Product) error {
				value, err := json.Marshal(p)
				if err != nil {
					return err
				}
				_, err = producer.Send(ctx, "product.created", mqueue.Message{Key: strconv.FormatUint(p.ID, 10), Value: value})
				return err
			}
			return nil
		},
		// 在 app.Module 里加 Consumers：
		Consumers: func(a *app.App) []app.Consumer {
			log := a.Log.Channel("product")
			return []app.Consumer{
				{Connection: "main", GroupID: "product.audit", Handler: func(ctx context.Context, msg mqueue.TopicMessage) error {
					log.InfoContext(ctx, "product created", "key", msg.Key, "value", string(msg.Value))
					return nil
				}},
			}
		},
```

**4. 运行。**

```bash
make init                                     # 建 products 表、topic product.created 和消费组 product.audit
go run ./cmd/app product create --name Desk   # 保存后发一条消息
go run ./cmd/app queue consumer lag           # product.audit 的 LAG 是 1：还没有消费
make consumer                                 # 另开终端运行，日志里有一行 msg="product created" ... key=1
```

消息在记录保存之后才发送：发送失败时，记录已经保存，请求却报错。要保证写库和发消息都不丢，用发件箱，做法见示例 `plus`。

