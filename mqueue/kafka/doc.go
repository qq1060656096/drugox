// Package kafka 是 mqueue 的 Kafka 驱动，在 init() 里以 kafka 为名注册，用 franz-go 连接 Kafka（3.x 及以上）。
// 位置就是 Kafka 的 offset，消费者就是 Kafka 的消费组，可以用 Kafka 自带的工具（如 kafka-consumer-groups.sh）查看。
//
// app 只自带 database 驱动，用 Kafka 的应用空导入本包后，queue 配置里才可以写 driver: kafka：
//
//	import _ "github.com/qq1060656096/drugox/mqueue/kafka"
//
// # 配置
//
//	queue:
//	  connections:
//	    default:
//	      driver: kafka
//	      brokers: [127.0.0.1:9092]  # broker 地址，必填；也可以写成逗号分隔的字符串，如 ${KAFKA_BROKERS}
//	      client_id: drugox          # 发给 broker 的客户端 ID，默认 drugox
//	      username: app              # SASL 用户名，不填时不认证
//	      password: ${KAFKA_PASSWORD}
//	      sasl_mechanism: plain      # plain（默认）、scram-sha-256 或 scram-sha-512
//	      tls: true                  # 用 TLS 连接，按系统的根证书校验 broker 的证书，默认 false
//	      create_topics: false       # 为 true 时 queue topic create 建 topic，给测试和本地开发用，默认 false
//
// PLAIN 把密码原样发给 broker，要和 tls 一起用。
//
// # topic
//
// topic 由运维建，分区数要和配置一致，启动消费者时检查（Manager.CheckTopics）；保留时间、副本数由 topic 自己的配置决定，
// 配置里的 retention 不使用。create_topics 为 true 时，CreateTopics（queue topic create）按配置的分区数建还不存在的 topic，
// 副本数和保留时间用 broker 的默认值，等各分区都有了 leader 才返回；为 false（默认）时返回 mqueue.ErrUnsupported，
// queue topic create 命令跳过这样的连接，只检查它的 topic。
//
// # 发送
//
// 一个连接共用一个生产者：分区由 mqueue 按 key 算好（和 Kafka Java 客户端一样用 murmur2），开着幂等写入，
// 等所有 ISR 副本确认（acks=all）后 Publish 才返回，不为凑批等待。一次 Publish 的多条记录出错时可能已经写进去一部分。
// 位置是 offset 的十进制字符串，时间截到毫秒（Kafka 保存的精度）。单条消息受 broker 的 message.max.bytes 限制（默认约 1 MiB）。
// 空内容写成长度为 0 的值而不是 null，在 compact 的 topic 里 null 表示删除这个 key。
//
// # 消费
//
// 每次 Consume 是 Kafka 消费组的一个成员：经典消费组协议，分配用 franz-go 默认的 cooperative-sticky，不自动提交。
// session_timeout 对应 session.timeout.ms，要在 broker 的 group.min.session.timeout.ms 和 group.max.session.timeout.ms
// 之间（默认 6 秒到 30 分钟），否则 Consume 返回错误；没有权限等不能重试的错误也一样，能重试的错误记日志后由 franz-go 重试。
//
// 每分到一个分区启动一个 Claim。poll 到的记录交给各分区的 Claim 之后才允许 rebalance，被收回的分区的旧记录不会交给新的 Claim。
// 分区被收回时先取消 Claim 的 ctx，等处理函数返回、提交完处理到的位置，才把分区交出去；所以 handle_timeout 要小于
// rebalance 超时（60 秒），否则这个成员会被踢出消费组。新消费组从 start 指定的位置开始，对应 auto.offset.reset。
//
// 一个分区读出来、还没处理的记录攒到 100 条时暂停拉取这个分区，取走到 50 条时恢复，在等重试延迟的分区不会把记录都读进内存。
//
// # 死信
//
// 查看死信（Conn.Read）不加入消费组，用一个只读那个分区的临时客户端，读到查询时分区的末尾就返回。
// 移动死信的游标（Conn.CommitOffset）用管理接口提交，消费组里有成员在运行时 broker 会拒绝。
//
// franz-go 自己的日志只转 warn 及以上，消息以 "kafka: " 开头。
package kafka
