# Add a message queue to an existing module

[简体中文](add-queue.md) | English

Commands run in the root of the generated project. Where code changes, only what to add is shown; the rest stays as generated.

For a new module, use `--with-queue`, see [Develop business modules](../../README.en.md#develop-business-modules). Below is how to add one yourself to a module you already generated, which also shows what `--with-queue` does; to have an AI coding assistant do it, see [Let an AI coding assistant add features to an existing module](ai-assistant.en.md).

The example: after a product is created, send a message to topic `product.created`; consumer group `product.audit` receives it and logs a line. Add them in the steps below.

Generate the project with a queue, then the module:

```bash
drugox new shop -m example.com/shop --queue database   # or --queue kafka
cd shop
go tool drugox module new product
```

**1. Declare the topic, producer and consumer group** in the `queue` section of `config/config.yaml`, under connection `main`, at the same level as `connection:`:

```yaml
    topics:
      - name: product.created
        partitions: 1
        retention: 168h
    producers:
      - name: product                # the code gets the producer by this name
        delivery_timeout: 5s
    consumers:
      - group_id: product.audit      # every consumer group needs a module that registers its handler in code
        topics: [product.created]
        auto_offset_reset: earliest
        session_timeout: 45s
        auto_commit_interval: 1s
        handle_timeout: 30s
        attempts: 3                  # a handler that returns an error runs 3 times in all
        backoff: 1s
        on_exhausted: drop           # drop the message when the attempts run out; to keep it for replay use dead_letter, see example queue
```

With Kafka, a producer also needs `acks`, `enable_idempotence` and `compression_type`; copy them from the configuration that `--example queue --queue kafka` generates.

**2. Leave a hook in the service for after a create.** In `internal/module/product/service/product.go`:

```go
type ProductService struct {
	uc *biz.ProductUsecase
	// Created 不为 nil 时在新建成功后调用；它返回错误时 CreateProduct 也返回错误，但记录已经保存了
	Created func(ctx context.Context, p Product) error
}

// CreateProduct now ends with:
	reply := &CreateProductReply{Product: toProduct(p)}
	if s.Created != nil {
		if err := s.Created(ctx, reply.Product); err != nil {
			return nil, err
		}
	}
	return reply, nil
```

**3. Send and consume in the module.** In `internal/module/product/module.go`, importing `encoding/json`, `strconv` and `github.com/qq1060656096/drugox/mqueue`:

```go
		Boot: func(_ context.Context, a *app.App) error {
			// ...the generated code; after svc is created, add:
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
		// add Consumers to app.Module:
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

**4. Run it.**

```bash
make init                                     # creates the products table, topic product.created and consumer group product.audit
go run ./cmd/app product create --name Desk   # saves the product, then sends a message
go run ./cmd/app queue consumer lag           # LAG of product.audit is 1: not consumed yet
make consumer                                 # in another terminal; the log has a line msg="product created" ... key=1
```

The message is sent only after the record is saved: if sending fails, the record is saved but the request reports an error. To lose neither the write nor the message, use an outbox, as example `plus` does.

