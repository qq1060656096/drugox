// Package mqueue 是按 Kafka 语义设计的消息队列，对应 Drupal 的 Queue API：业务代码往 topic 发送消息，
// 消费者在后台一条条处理。同一套代码可以跑在不同的后端上，后端由驱动实现，以空导入启用，
// 每个后端只用它自己的原生机制，能力以 Kafka 为上限。
//
// # 概念
//
//   - topic：一类消息，如 order_created。分成若干分区（partition），分区内的消息有序。
//     topic 不自动创建，配置里声明的名字就是后端里的实际名字，没有前缀。
//   - key：同一个 key 的消息写到同一个分区（Kafka Java 客户端的 murmur2 哈希），按发送的顺序处理；
//     没有 key 的消息轮流写到各个分区。
//   - 消费者：在代码里定义（Consumer），名字全局唯一，同时是消费组 ID。不同的消费者各收一份全量消息；
//     同一个消费者跑多个实例时分摊分区，一个分区同一时间只在一个实例上处理。
//   - 位置（position）：消息在分区里的位置，由驱动决定格式。处理完的位置提交后，重启从提交的位置之后继续。
//
// # 配置
//
// 配置在 queue 段。消费者用到的所有 topic（订阅的、重试的、死信的）都要在 topics 里声明，
// connection、partitions、retention 必须写，retention 为 0 表示永久保留：
//
//	queue:
//	  connections:
//	    default:
//	      driver: database
//	      group: queue
//	  topics:
//	    order_created:              {connection: default, partitions: 12, retention: 168h}
//	    order_send_email_retry_10s: {connection: default, partitions: 3, retention: 24h}
//	    order_send_email_dlq:       {connection: default, partitions: 3, retention: 720h}
//	  consumers:
//	    default:                    # 消费者的默认配置，6 项都要写
//	      start: earliest           # 新消费组从最早（earliest）还是最新（latest）开始读
//	      session_timeout: 45s      # 实例多久没有心跳就把它的分区交给别的实例
//	      handle_timeout: 30s       # 处理一条消息的超时
//	      attempts: 3               # 原地处理几次
//	      backoff: 1s               # 原地重试的间隔，每次翻倍，最多 1 小时
//	      commit_interval: 1s       # 多久提交一次位置，0 表示每条都立即提交
//	    order_send_email:           # 每个消费者一段，覆盖默认配置
//	      retry:
//	        - {delay: 10s, topic: order_send_email_retry_10s}
//	      dead_letter_topic: order_send_email_dlq   # 必须写，"" 表示不要死信，失败的消息丢弃
//
// 代码里注册的消费者和配置里的消费者必须一一对应。重试 topic、死信 topic 只属于一个消费者，
// 业务代码不能发送到它们，其他消费者也不能订阅。一个消费者的所有 topic 要在同一个连接上。
//
// # 发送和处理
//
//	m, err := mqueue.New(cfg, env, []mqueue.Consumer{{
//		Name:   "order_send_email",
//		Topics: []string{"order_created"},
//		Handler: func(ctx context.Context, msg mqueue.Message) error {
//			return sendEmail(ctx, msg.Value)
//		},
//	}})
//	r, err := m.MustTopic("order_created").PublishJSON(ctx, "order:1001", order)
//	err = m.Run(ctx) // 一直运行到 ctx 结束
//
// 发送返回消息写到的分区和位置（PublishResult，对应 Kafka 的 RecordMetadata），和处理时 Message 里的 Partition、
// Position 一样，可以记进日志，把发送和处理对上。一次 Publish 可以发送多条，返回的结果和消息一一对应。
//
// 启动时 Run 检查用到的 topic 在后端里存在、分区数和配置一致，不一致时返回 ErrTopicMismatch。
//
// # 投递保证
//
// 投递是至少一次（at-least-once），本包不去重：
//
//   - Publish 是同步的，返回 nil 时消息已经持久化；返回错误时消息可能已经写进去了，重发会产生重复。
//   - 处理成功后才提交位置，提交前进程退出时，重启后会再处理一次。
//
// 所以 Handler 必须能重复执行（幂等），如按业务 ID 判断是否已经处理过。
//
// # 失败处理
//
// Handler 返回错误时，先原地重试，共处理 attempts 次，间隔按 backoff 翻倍；还失败就转到第一档重试 topic，
// 等到写入时间加上 delay 再处理一次，失败再转到下一档；最后一档也失败时转进死信 topic，没有死信时丢弃。
// Handler 返回 Permanent 包装的错误时跳过所有重试，直接转进死信。panic 当作失败处理。
//
// 转到重试 topic、死信 topic 的消息带着 mqueue. 开头的 header（见 HeaderTopic 等），记录原消息的 topic、
// 分区、位置、时间、处理次数，死信里还有消费者名和错误信息。Handler 收到的 Message 里 Topic、Partition、
// Position、Time 始终是原消息的，Attempt 是累计第几次处理。写入重试 topic、死信 topic 失败时按退避一直重试，
// 写进去之前原消息不提交，这个分区停在这条消息上。
//
// 每条进死信的消息记一条 error 日志。
//
// # 死信
//
// 每个消费者在死信 topic 上有一个游标，即消费组 DeadLetterGroup(消费者名) 的提交位置：之前的死信处理过，之后的还没处理。
// DeadLetterLag、DeadLetters、DeadLetter 查看死信；ReplayDeadLetters 把死信写到消费者的第一个重试 topic，
// 由运行中的消费者按重试的流程重新处理；SkipDeadLetters 不处理，只移动游标。死信不删除，按死信 topic 的保留时间过期。
// drugox 应用里用 queue dead-letter 命令操作，见 app 包。
//
// # 停止
//
// Run 的 ctx 结束后不再读新消息；Handler 收到的 ctx 不随之取消（只有 handle_timeout 的截止时间），
// 正在处理的消息处理完并提交后 Run 才返回。等待重试延迟、原地重试的间隔时停止，这条消息不提交，下次重新处理。
//
// # 租户和日志
//
// 发送时 ctx 里的租户 ID（mtenant.WithID）随消息写进 x-tenant-id header（mtenant.Key），处理时放回 Handler 的 ctx。
// Handler 的 ctx 里有日志字段 consumer、topic、partition、position、attempt，消息带着租户 ID 时还有 x-tenant-id；
// 本包记的处理失败、转到重试 topic 和死信的日志也带着 x-tenant-id。
//
// # 驱动
//
// 驱动实现 Conn 和 Claim，在 init() 里用 Register 注册，参数用 DecodeOptions 解码。Conn.Consume 按消费组分配分区，
// 每分到一个分区调用一次 ClaimFunc，分区被收回时取消它的 ctx；mqueue 在 ClaimFunc 里串行处理这个分区的消息，
// 处理完按 commit_interval 调用 Claim.Commit；查看、处理死信时用 Conn.Read、Conn.CommitOffset 不加入消费组地读和提交。
// 分区计算、重试、死信、header 都由 mqueue 完成，驱动只负责读写和消费组。
// 驱动用 internal/mqueuetest 的一致性测试验证。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                       mqueue
//	\Drupal::queue('name')                       Manager.Topic("name")
//	QueueInterface::createItem($data) 返回的 ID  Topic.Publish、Topic.PublishJSON 返回的分区和位置
//	@QueueWorker 插件                             Consumer
//	QueueWorkerInterface::processItem($data)     Handler
//	claimItem、deleteItem、releaseItem            自动完成：处理成功后提交位置
//	RequeueException                             Handler 返回错误，原地重试
//	DelayedRequeueException                      重试 topic（retry 里的 delay）
//	SuspendQueueException                        不做，下游不可用时返回错误，靠重试和死信
//	cron 里处理队列（@QueueWorker 的 cron）        常驻进程运行 Run（queue consumer run 命令）
//	drush queue:run                              queue consumer run
//	drush queue:list                             queue topic list、queue consumer lag
//	DatabaseQueue（queue 表）                     database 驱动
//	一个队列只有一个 worker，处理完删除            一个 topic 可以有多个消费者，各收一份，消息按 retention 保留
//
// # 不做
//
// 去重、自动建 topic、topic 前缀、业务延迟消息、优先级、事务和恰好一次（exactly-once）、跨分区的顺序都不做。
package mqueue
