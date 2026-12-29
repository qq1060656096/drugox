// Package kafka 是 mqueue 的 Kafka 驱动，在 init() 里以 kafka 为名注册，用 franz-go 连接 Kafka（2.4 及以上）。
// 概念都是 Kafka 自己的：topic 就是 Kafka 的 topic，消费组就是 Kafka 的消费组，位置就是 offset，
// 用 Kafka 自带的工具（如 kafka-consumer-groups.sh）看到的积压和 queue consumer lag 一样。
//
// app 已经空导入本包，队列连接的 connection 块里直接写 driver: kafka。
//
// # 连接
//
// 名字照 Kafka 的配置名换算：点换成下划线；Java 客户端没有单独一项的（用户名、密码、CA 证书）用 librdkafka 的名字。
// 除了 ssl_ca_location，每一项都没有默认值。
//
//	queue:
//	  - name: main
//	    connection:
//	      driver: kafka
//	      bootstrap_servers: ${KAFKA_BOOTSTRAP_SERVERS}  # bootstrap.servers，逗号分隔，必填
//	      client_id: order-service               # client.id，必填；这个连接的所有客户端共用，出现在 broker 的日志和配额里
//	      security_protocol: SASL_SSL            # security.protocol，必填：PLAINTEXT、SSL、SASL_PLAINTEXT 或 SASL_SSL
//	      sasl_mechanism: SCRAM-SHA-256          # sasl.mechanism：PLAIN、SCRAM-SHA-256 或 SCRAM-SHA-512
//	      sasl_username: app                     # sasl.username（librdkafka 的叫法）
//	      sasl_password: ${KAFKA_PASSWORD}       # sasl.password（librdkafka 的叫法）
//	      ssl_ca_location: /etc/kafka/ca.pem     # ssl.ca.location（librdkafka 的叫法），可以不写：不写时用系统的根证书
//
// security_protocol 是 SASL_PLAINTEXT 或 SASL_SSL 时，sasl_mechanism、sasl_username、sasl_password 都必填，否则都不可以写；
// ssl_ca_location 只在 SSL、SASL_SSL 时可以写。不支持客户端证书。
//
// # 生产者
//
//	producers:
//	  - name: order
//	    delivery_timeout: 120s       # delivery.timeout.ms：一次发送最多等多久，也是消息在后台最多再试多久
//	    acks: all                    # acks：all 等所有同步副本，1 只等 leader
//	    enable_idempotence: true     # enable.idempotence：为 true 时 acks 必须是 all
//	    compression_type: zstd       # compression.type：none、gzip、snappy、lz4 或 zstd
//
// 这三项也都必填。每个生产者是一个单独的 Kafka 生产者客户端，所以同一个连接上可以有参数不同的生产者。
// 发送是同步的，不为凑批等待（linger 为 0），并发发送时照样合批。有 key 的消息按 murmur2 对分区数取模定分区，
// 和 Kafka 的 Java 客户端一样（等于 mqueue.KeyPartition）；没有 key 的由 franz-go 的 sticky 分区器分散。
// 写入成功后记录的时间截到毫秒，是 Kafka 保存的精度。
//
// 发送前先向 broker 查 topic 存不存在，不存在时返回 mqueue.ErrTopicNotFound，一条都不发；所有元数据请求都不要求
// broker 自动建 topic，broker 开着 auto.create.topics.enable 也不会被建出来。查到存在的 topic 记下来，之后不再查；
// 之后被删了，发送失败时同样返回 mqueue.ErrTopicNotFound。
//
// delivery_timeout 一到或者 ctx 更早结束时，Send 马上返回错误，这时消息可能已经写进去了，也可能还没有发出去。ctx 结束
// （如客户端断开）不取消已经交给 franz-go 的消息：franz-go 取消一条时，同一个分区里缓冲着的消息全部失败，会连累别的请求。
// 它们在后台接着发，从发送算起满 delivery_timeout（不到 1 秒的算 1 秒）还没写进去才放弃；这时已经发给 broker、在等应答的
// 要等这个请求有了结果或者超时。所以返回了错误的消息可能过一会儿才写进去。放弃一条时，同一个分区里排在它后面的也一起失败：
// franz-go 不会跳过一条去写后面的。
//
// 幂等写入时 franz-go 默认要等已经发出的请求有了结果才肯放弃，这里打开了 AllowIdempotentProduceCancellation：到时间就放弃，
// 代价是调用方随后自己重发的那一条 broker 去不了重，这种重复本来就由处理函数去重。
//
// 写死信不经过配置里的生产者，用一个单独的客户端：固定 acks=all，不开幂等写入（不要求 IdempotentWrite 权限）。
// 别的系统写的消息可能超过 mqueue.MaxMessageBytes，进死信时只受死信 topic 的 max.message.bytes（默认约 1 MiB）限制：
// 超过时写不进去，一直重试，分区停在这条上，日志里的错误指出要调大这个 topic 的 max.message.bytes，调大后自动接着处理。
//
// # 消费
//
// 每次 Consume 是 Kafka 消费组的一个成员：经典消费组协议，分配用 franz-go 默认的 cooperative-sticky，不自动提交，
// 处理完的位置由 mqueue 按 auto_commit_interval 提交。session_timeout 对应 session.timeout.ms，要在 broker 的
// group.min.session.timeout.ms 和 group.max.session.timeout.ms 之间（默认 6 秒到 30 分钟），否则 Consume 返回错误；
// 心跳间隔取 session_timeout 的三分之一，最多 3 秒。没有权限等再试也没用的错误同样让 Consume 返回错误，
// broker 暂时不通等能重试的错误记一条 warn 日志后由 franz-go 一直重试。订阅的 topic 在运行中被删掉时也一直重试，
// 不返回错误（和 Kafka 自己的客户端一样），topic 重建后接着消费。
//
// 每分到一个分区启动一个 Claim。poll 到的记录交给各分区的 Claim 之后才允许 rebalance，被收回的分区的旧记录不会交给新的 Claim。
// 分区被收回时先取消 Claim 的 ctx，等处理函数返回、提交完处理到的位置，才把分区交出去，最多等 rebalance 超时
// （rebalance.timeout.ms，取 60 秒和 handle_timeout 加 10 秒中较大的），过了 broker 会把这个成员踢出消费组。
// 一个分区读出来、还没处理的记录攒到 100 条时暂停拉取这个分区，取走到 50 条时恢复，在原地重试的分区不会把记录都读进内存。
//
// # 消费组的位置
//
// InitOffsets（queue consumer create）用管理接口给消费组在还没有提交过位置的分区上提交起始位置。消费组里有成员在运行时
// 什么都不做，返回 0：broker 不接受组外对运行中的消费组提交位置，这些分区由运行着的成员按 auto_offset_reset 定。
// CommitOffset（移动死信游标）同样用管理接口提交，消费组里有成员在运行时 broker 会拒绝，返回错误；死信消费组没有常驻的成员。
//
// 新集群上第一次用到消费组时，broker 才开始建 __consumer_offsets，InitOffsets 和 Lag 最多等 30 秒，等到它就绪。
//
// 没有成员的消费组提交的位置只保留 broker 的 offsets.retention.minutes（默认 7 天）。死信消费组正是这样：
// 超过这么久没人处理死信，游标会被清掉，处理过、跳过的死信重新显示成待处理。所以 offsets.retention.minutes 要设得
// 不短于死信 topic 的保留时间。queue consumer create 定下的起始位置也一样，过了这段时间还没有消费者启动，等于没建。
//
// # topic
//
// Topics（queue topic list）的实际保留时间读 topic 的 retention.ms，-1（永久保留）记作 0；读不到时（账号没有
// DescribeConfigs 权限）是 mqueue.RetentionUnknown，不算和配置不一致。CreateTopic（queue topic create）按配置的
// 分区数和保留时间建 topic，retention 为 0 时写 retention.ms=-1，副本数用 broker 的默认值；topic 已经存在时不发建 topic
// 的请求，所以没有建 topic 权限的账号对已经建好的 topic 执行也不报错。建完等各分区都有了 leader 才返回。
//
// # 权限
//
// 应用的账号用到的 ACL：
//
//	发送（生产者、写死信）              所在连接上的每个 topic：Write（发送前查 topic 用的 Describe 包含在内）
//	enable_idempotence: true            Kafka 2.8 之前还要集群的 IdempotentWrite
//	运行消费者                          订阅的 topic：Read；消费组：Read；死信 topic：Write
//	queue consumer lag                  订阅的 topic：Describe；消费组：Describe
//	queue consumer create               订阅的 topic、死信 topic：Read（提交位置要用）；消费组、死信消费组：Read、Describe
//	queue dead-letter 的子命令          死信 topic：Read；死信消费组：Read、Describe
//	queue topic list                    topic：Describe；读实际的保留时间还要 DescribeConfigs，没有时显示 unknown
//	queue topic create                  建 topic：Create（topic 都已经存在时不需要）
//
// 运维照 queue topic list、queue consumer list 的表建好 topic 和消费组、给好权限的话，应用的账号不需要 Create 和 DescribeConfigs。
//
// franz-go 自己的日志只转 warn 及以上，消息以 "kafka: " 开头。
//
// 不做：异步发送、事务、恰好一次、客户端证书、KIP-848 的新消费组协议。
package kafka
