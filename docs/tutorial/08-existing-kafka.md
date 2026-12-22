# 第 8 章 接入老系统：消费已有的 Kafka

简体中文 | [English](08-existing-kafka.en.md)

图书馆原来就有一套借阅系统：每还一本书，它往自己的 Kafka 写一条消息；给读者加积分的接口也早就有了，只能在内网调用。现在要还书自动加积分，缺的只是从 Kafka 到接口的这一段。这一章用示例 `legacy` 写一个单独的消费者进程把它补上，老系统一行代码都不用改。

不接老系统时可以跳过这一章。

## 目标

- 消费别的系统写在已有 Kafka 里的消息，不影响它原来的消费者。
- 逐条调用内网接口，分清哪些失败要重试，哪些直接进死信。
- 接口停机时不丢消息，恢复后接着处理。
- 把示例换成自己的 Kafka 和接口。

## 前提

- 第 3 章（消息队列）：消费组、重试、死信和 `queue` 命令。
- Docker：示例用它启动一个 Kafka，代替老系统的那个。

## 步骤

1. 生成项目并初始化：

   ```bash
   drugox new library-legacy --example legacy --mod-path example.com/library
   cd library-legacy
   cp .env.example .env
   make up        # 启动 Kafka
   make init      # 建 topic 和消费组
   ```

2. 照生成项目 `README.md` 里“示例：legacy”一节的步骤跑一遍：
   - 往 Kafka 直接写还书消息，读者的积分加上了，重复的消息只加一次；
   - 没登记的读者被接口拒绝，消息进死信，登记后重放成功；
   - 老系统停机时消费者原地重试，恢复后自动接着处理。

3. 读配置：已有的 topic 怎么声明。`config/config.yaml` 的 `queue` 段：
   - `legacy_returns` 是老系统的 topic，`partitions`、`retention` 照实际值填。只有消费组，没有生产者。
   - `group_id: loanpoints.award` 是一个新的消费组，和老系统自己的消费者各收一份。
   - `auto_offset_reset: latest` 只处理以后的还书。写成 `earliest` 时，还保留着的历史消息都会调一遍接口。
   - `attempts: 10`、`backoff: 1s` 决定接口停机多久以内不进死信：等待时间每次翻倍，加起来约 8 分半。

4. 读代码：解码。`internal/module/loanpoints/entry/consumer.go` 的 `LoanReturned` 只声明用得到的字段，其他字段忽略。消息的格式由老系统决定，空消息、解码失败、缺字段都返回 `mqueue.Permanent`，直接进死信，不挡住后面的消息。

5. 读代码：调用接口。`internal/module/loanpoints/service/point.go` 的 `HandleLoanReturned` 把接口的结果分成三种：

   | 接口的结果 | 怎么处理 |
   | --- | --- |
   | 状态码 2xx，响应是 `{"code":0}` | 成功，提交位置 |
   | 400、413、422 | 内容被拒绝，再试也没用，直接进死信 |
   | 连不上、超时、5xx、401、404、跳转、`code` 不是 0 | 修好接口或配置后会恢复，原地重试，次数用完后进死信 |

   有两处容易写错。只看状态码不够：很多老接口出错时也返回 200，要再看响应里的 `code`。也不要跟随跳转：登录失效时接口可能跳到登录页，跟过去会拿到 200，消息就被当成处理成功了。

6. 确认接口能去重。消息至少投递一次：接口已经加了分、响应却超时，或者消费者在提交位置之前退出，同一条消息会再处理一次。示例的接口按 `loan_id` 去重。接口不能去重时，先给它加上，或者在自己的库里记下处理过的 `loan_id`，减少重复。

7. 换成自己的 Kafka 和接口。照生成项目 `README.md` 里“接真实的老系统时”的步骤改，先在测试环境跑通。上线时注意：
   - 用 `queue topic list` 确认能看到已有的 topic，再用 `queue topic create loanpoints.award.dlq` 只建死信 topic。不要用 `--all`：topic 的名字写错时，它会建出一个空的 topic。
   - 先用 `queue consumer create --all` 定下起始位置，再启动 `queue consumer run --all`，两步之间写进来的消息不会漏。
   - 消费者没有 HTTP 端口，不用配 `/readyz`。给 `message moved to dead letter topic` 这条日志配上告警，它表示有消息要人处理。

## 进一步了解

- **接替老系统原来的消费者、只读账号、事务消息、大消息**：见 [mqueue：消费已有的 Kafka](../../mqueue/README.md#消费已有的-kafka)。
- **处理得快一点**：一个分区一次只处理一条，同时调用接口的数量最多是 topic 的分区数。接口慢时先让接口变快；分区数是老系统定的，增加分区会改变 key 对应的分区，要和它商量。
- **接口长时间停机**：次数用完的消息会一条条进死信，恢复后用 `queue dead-letter replay loanpoints.award --all` 重放。知道要停很久时，直接停掉消费者，消息留在 Kafka 里，恢复后再启动，只要不超过 topic 的保留时间。
- **自己落库，不调接口**：把 `service` 换成写自己的库，用唯一键去重，就是第 3 章的 `bookimport`。
- **账号要哪些权限**：见 [kafka 包的文档](../../mqueue/kafka/doc.go)的“权限”一节。

## 相关概念

- [mqueue：失败处理](../../mqueue/README.md#失败处理)：重试、`Permanent` 和次数用完以后。
- [mqueue：租户和日志](../../mqueue/README.md#租户和日志)：可以配告警的日志文字。
- [部署和运维：进程](../guides/deploy.md#进程)：消费者单独运行和扩容。

上一章：[第 7 章 上线](07-ship.md)
