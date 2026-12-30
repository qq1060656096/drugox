// Package mqueue 是概念、配置名和处理模型都和 Kafka 一致的消息队列：业务代码只写发什么、怎么处理。
// 后端是 Kafka 或数据库，共用一套代码，换后端只改配置，但没处理的消息和死信不会跟着搬过去。投递是至少一次。
//
// # 对象
//
// 对象只有三个，消息有两种：
//
//   - 连接（Connection）：queue 段的一项，对应一个后端。它是入口，代码里总是先取连接。
//   - 生产者（Producer）：在连接上按名字取，是配置里的一组发送参数，不绑定 topic，发送的是 Message。
//   - 消费者（Consumer）：在连接上给配置里的一个消费组（group_id）注册处理函数，收到的是 TopicMessage。
//   - Message 是 Key、Value、Headers；TopicMessage 是 Message 加上 Topic、Partition、Offset、Time、Attempt。
//
// topic 不是对象，只是连接的配置里的一个名字和对它的要求。
//
// # 配置
//
// queue 段是连接的列表。连接按用途起名（main、events），不按后端起名；换后端改 connection 块和生产者的参数：
//
//	queue:
//	  - name: main
//	    connection:
//	      driver: kafka                       # 或 database，见 mqueue/kafka、mqueue/database 包
//	      bootstrap_servers: "${KAFKA_BOOTSTRAP_SERVERS}"
//	      client_id: shop
//	      security_protocol: SASL_SSL
//	      sasl_mechanism: SCRAM-SHA-256
//	      sasl_username: "${KAFKA_USERNAME}"
//	      sasl_password: "${KAFKA_PASSWORD}"
//	    topics:                               # 这个连接上程序读写的所有 topic，死信 topic 也在这里
//	      - name: order.created
//	        partitions: 6
//	        retention: 168h                   # 0 表示永久保留
//	      - name: order.inventory.dlq
//	        partitions: 3
//	        retention: 720h
//	    producers:
//	      - name: order
//	        delivery_timeout: 120s            # 一次发送最多等多久
//	        acks: all                         # 下面三项是 Kafka 的，数据库连接上不可以写
//	        enable_idempotence: true
//	        compression_type: zstd
//	    consumers:
//	      - group_id: order.inventory
//	        topics:
//	          - order.created
//	        auto_offset_reset: earliest       # 还没有位置的分区从哪开始：earliest / latest
//	        session_timeout: 45s              # 进程挂掉多久后它的分区交给别的进程
//	        auto_commit_interval: 1s          # 多久提交一次处理到的位置，0 表示每条立即提交
//	        handle_timeout: 30s               # 处理一条消息的超时
//	        attempts: 5                       # 一条消息一共处理几次
//	        backoff: 1s                       # 两次之间等多久，每次翻倍，最长 1 小时
//	        on_exhausted: dead_letter         # 次数用完后：dead_letter 进死信，drop 丢弃
//	        dead_letter_topic: order.inventory.dlq
//	        dead_letter_group_id: order.inventory.dead-letter
//
// 每一项都必填，没有默认值；用不到的 topics、producers、consumers 可以整块不写。名字写在 name、group_id 里，
// 就是后端里的真实名字，运维照着配置建。写错、多写、少写都在 New（应用启动）时失败，错误一次报全，每条指出是哪一项，
// 如 queue[main].consumers[order.inventory].backoff: required。启动时不连后端。
//
// # 发送
//
//	q := m.MustConnection("main")
//	results, err := q.MustProducer("order").Send(ctx, "order.created",
//		mqueue.Message{Key: "A1001", Value: b})
//
// 发送是同步的，返回每条消息的 partition 和 offset；一次可以发多条，都发往同一个 topic。同一个 key 进同一个分区
// （Kafka 默认的 murmur2）。发送前先对照声明过的 topic，没声明过的直接返回 ErrTopicNotAllowed，一条都不发；
// 单条最大 1000 KiB；topic 在后端里不存在时返回 ErrTopicNotFound，不自动建。
//
// 超时或出错时不知道写没写进去，mqueue 不自动重发，由业务兜底：在本地事务里写业务数据和待发送的消息，
// 发送成功后删除，没发成功的由计划任务重发。
//
// # 消费
//
//	q.MustConsumer("order.inventory", reserveStock)
//
//	func reserveStock(ctx context.Context, m mqueue.TopicMessage) error {
//		var o OrderCreated
//		if err := json.Unmarshal(m.Value, &o); err != nil {
//			return mqueue.Permanent(err) // 内容不对，再试也没用
//		}
//		return stock.Reserve(ctx, o.OrderID) // 出错会重试，必须能重复执行
//	}
//
// 代码只给 group_id 和处理函数，其余都在配置里。配置里的消费组要和代码里注册的一一对应：配置里没有的 group_id
// 在注册的那一句失败，配置里有而没有注册的由 CheckConsumers 报出。消费者由 Run 运行（drugox 应用里是
// queue consumer run 命令，在独立的进程里，不在 serve 里）。
//
// 一次处理一条，分区内按顺序，不同的分区同时处理。处理完才提交 offset，所以是至少一次投递，处理函数必须能重复执行。
// 失败（返回错误、超时、panic）后原地重试，一共处理 attempts 次，间隔从 backoff 起每次翻倍；返回 Permanent 就不再重试。
// 次数用完后按 on_exhausted：dead_letter 写进死信 topic（等所有副本确认，写不进就一直重试，分区停在这条上），
// drop 记一条 error 日志后丢掉。
//
// # 死信
//
// 每个 on_exhausted 是 dead_letter 的消费组都有自己专用的死信 topic 和死信消费组。死信上带着原来的 topic、partition、
// offset、时间，以及处理的次数和最后一次的错误（见 HeaderTopic 等）。死信消费组在死信 topic 上提交的 offset 就是游标：
// 之前的处理过，之后的待处理。Connection 的 DeadLetterPending、DeadLetters、DeadLetter 查看死信；
// ReplayDeadLetters 直接调用处理函数，不往任何 topic 写，遇到失败就停；SkipDeadLetters 只把游标往后移。
//
// Kafka 的 offsets.retention.minutes 要不短于死信 topic 的保留时间，否则游标会被清掉，处理过的死信重新显示成待处理。
//
// # topic 和消费组
//
// Connection 的 Topics、CreateTopic 查看和建 topic，Groups、CreateGroup、Lag 查看消费组、给消费组定下起始位置、
// 查看积压。已经有的不动，可以重复执行。分区数、保留时间和配置不一致时只是标出来，不影响收发；只有 topic 不存在才算错。
// 没有“允不允许建”的开关，能不能建由后端的权限决定。部署顺序：迁移、建 topic、建消费组、启动。
//
// # 租户和日志
//
// 发送时 ctx 里的租户 ID（mtenant.WithID）随消息写进 x-tenant-id header（mtenant.Key），处理时放回处理函数的 ctx。
// 处理函数的 ctx 里有日志字段 group_id、topic、partition、offset、attempt，消息带着租户时还有 x-tenant-id。
// 本包记的日志用固定的文字：consumer started、consumer stopped、consumer failed、message handling failed、
// handler panicked、handler still running after handle_timeout、message moved to dead letter topic、message dropped、
// write dead letter failed, retrying、commit failed、dead letters replayed、dead letters skipped、dead letter replay stopped。
//
// # 驱动
//
// 一种后端实现 Driver、Conn 和 Claim，在 init() 里用 Register 注册。重试、死信、header、租户、校验都在本包里只做一份，
// 驱动只管读写、分区和消费组，用 internal/mqueuetest 的同一套测试验证。
//
// # 不做
//
// 异步发送、事务和恰好一次、重试 topic、延迟消息、批量处理、指标、客户端证书都不做。
package mqueue
