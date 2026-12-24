# 第 8 章 接入老系统：消费已有的 Kafka

简体中文 | [English](08-existing-kafka.en.md)

一个老商城要补上“自动确认收货”：买家收到货后一直没点确认，到期由系统替他确认。商城的定时任务每天挑出到期的订单，一单一条消息写进已有的 Kafka；确认收货的接口也早就有了，只能在内网调用。缺的只是从 Kafka 到接口的这一段。这一章从一个空项目开始，做一个只消费消息的进程把它补上，商城的代码一行都不用改。

这一章不接着图书馆往下做，可以单独读；没有老系统要接时可以跳过。

## 目标

- 从空项目生成一个只消费消息的模块，消费别的系统写在已有 Kafka 里的 topic。
- 逐条调用内网接口，分清哪些结果算处理完，哪些要重试，哪些直接进死信。
- 接口停机时不丢消息，恢复后接着处理。

## 前提

- 第 1 章装好的命令行和 C 编译器。
- 大致知道第 3 章讲的消费组、重试和死信。
- Docker：用它启动一个 Kafka，代替商城的那个。手边有测试环境的 Kafka 时不需要。

## 步骤

1. 生成空项目，启动 Kafka：

   ```bash
   drugox new mall-worker --queue kafka --commands queue,config,version --mod-path example.com/mall-worker
   cd mall-worker
   cp .env.example .env
   make up
   ```

   没写 `--profile`，用的是默认的 profile `empty`：没有业务模块的空项目，带一个业务库。`--commands` 让编译出的程序只带这几个命令。没有 `serve`，所以它没有 HTTP 端口，就是一个消费者。

   再建一个 topic，当作商城早就有的那个：

   ```bash
   docker compose exec kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 \
     --create --topic mall.order.confirm_due --partitions 6
   ```

   用测试环境的 Kafka 时，跳过 `make up` 和建 topic，把 `.env` 的 `KAFKA_BOOTSTRAP_SERVERS` 改成它的地址。

2. 生成消费模块。`--consume` 后面是已有的 topic：

   ```bash
   go tool drugox module new receipt --consume mall.order.confirm_due
   ```

   它只生成消费者，没有表、迁移和接口：

   ```text
   internal/module/receipt/
     module.go             组装：Boot 里创建 service，Consumers 把消费组交给处理函数
     entry/consumer.go     把消息解码成 service 的事件，把错误转成重试或进死信
     service/receipt.go    ReceiptService，放配置和 HTTP 客户端
     service/event.go      消息的字段，以及收到消息后要做的事
   ```

   它还在 `cmd/app/main.go` 里注册了模块，在 `config/config.yaml` 的 `queue` 段加了三样东西：
   - topic `mall.order.confirm_due`：只是声明要用它，不会去改 Kafka 上的那个；
   - 消费组 `receipt.consumer`：一个新的消费组，不影响商城自己的消费者。`auto_offset_reset: latest` 表示只处理以后的消息；
   - 死信 topic `receipt.consumer.dlq`：处理不了的消息放在这里。

3. 照实际的 topic 改配置：

   ```bash
   go run ./cmd/app queue topic list mall.order.confirm_due
   ```

   ```text
   NAME                    CONNECTION  PARTITIONS  RETENTION  ACTUAL_PARTITIONS  ACTUAL_RETENTION  STATUS
   mall.order.confirm_due  main        3           168h       6                  168h              partitions_mismatch
   ```

   列出了实际的分区数，说明地址和名字都写对了；名字写错时状态是 `missing`，地址写错时连不上。实际有 6 个分区，生成的配置写的是 3，把 `config/config.yaml` 里它的 `partitions` 改成 6，`retention` 也照实际的填。写得不一样不影响消费，但以后看状态时分不清是不是出了问题。

4. 准备一个接口。真实的接口还连不上时，写一个小程序代替它，新建 `tools/fakemall/main.go`：

   ```go
   // fakemall 代替老商城的确认收货接口，只在本机练习时用，接上真实的接口后删掉。
   // 订单在内存里，重启后恢复原样；参数是要多加的订单号，如 go run ./tools/fakemall M1009。
   package main

   import (
   	"encoding/json"
   	"log"
   	"net/http"
   	"os"
   	"sync"
   )

   func main() {
   	orders := map[string]string{"M1001": "shipped", "M1002": "refunding", "M1003": "shipped", "M1004": "shipped"}
   	for _, no := range os.Args[1:] {
   		orders[no] = "shipped"
   	}
   	var mu sync.Mutex
   	http.HandleFunc("POST /internal/orders/confirm-receipt", func(w http.ResponseWriter, r *http.Request) {
   		var req struct {
   			OrderNo string `json:"order_no"`
   		}
   		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
   			http.Error(w, err.Error(), http.StatusBadRequest)
   			return
   		}
   		mu.Lock()
   		defer mu.Unlock()
   		code, msg := 0, "confirmed"
   		switch orders[req.OrderNo] {
   		case "shipped":
   			orders[req.OrderNo] = "received"
   		case "received":
   			msg = "already confirmed"
   		case "":
   			code, msg = 1002, "order not found"
   		default:
   			code, msg = 1001, "order is "+orders[req.OrderNo]
   		}
   		log.Println(req.OrderNo, msg)
   		w.Header().Set("Content-Type", "application/json")
   		_ = json.NewEncoder(w).Encode(map[string]any{"code": code, "msg": msg})
   	})
   	log.Fatal(http.ListenAndServe("127.0.0.1:18081", nil))
   }
   ```

   它和很多老接口一样：出错时状态码也是 200，要看响应里的 `code`。

5. 把接口地址放进配置。在 `config/config.yaml` 最后加上 `receipt` 段，段名就是模块名：

   ```yaml
   # 自动确认收货（receipt 模块）
   receipt:
     url: "${MALL_CONFIRM_URL:-http://127.0.0.1:18081/internal/orders/confirm-receipt}"  # 老商城的确认收货接口，真实的地址写在 .env 里
   ```

   `internal/module/receipt/service/receipt.go` 整个换成：

   ```go
   package service

   import (
   	"fmt"
   	"log/slog"
   	"net/http"
   	"net/url"
   )

   // Config 是 config/config.yaml 的 receipt 段。
   type Config struct {
   	// URL 是老商城确认收货接口的完整地址，必填。
   	URL string `mapstructure:"url"`
   }

   // ReceiptService 调用老商城的确认收货接口，在模块的 Boot 里创建，交给 entry 包的消费者使用，可以并发使用。
   type ReceiptService struct {
   	cfg    Config
   	log    *slog.Logger
   	client *http.Client
   }

   // NewReceiptService 创建 ReceiptService，接口地址不对时返回错误，应用不启动。
   func NewReceiptService(cfg Config, log *slog.Logger) (*ReceiptService, error) {
   	u, err := url.Parse(cfg.URL)
   	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
   		return nil, fmt.Errorf("receipt.url: invalid url %q", cfg.URL)
   	}
   	return &ReceiptService{cfg: cfg, log: log, client: &http.Client{
   		// 不跟随跳转：登录失效时老系统常常跳到登录页，跟过去拿到的 200 不是接口的响应
   		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
   	}}, nil
   }
   ```

   `internal/module/receipt/module.go` 里的 `Boot` 换成：

   ```go
   		Boot: func(_ context.Context, a *app.App) (err error) {
   			var cfg service.Config
   			if err := a.Config.Decode("receipt", &cfg); err != nil {
   				return err
   			}
   			svc, err = service.NewReceiptService(cfg, a.Log.Channel("receipt"))
   			return err
   		},
   ```

6. 写收到消息后要做的事。先定好接口的每种结果怎么处理：

   | 接口的结果 | 怎么处理 | 代码返回 |
   | --- | --- | --- |
   | `code` 是 0：确认成功，或者早就确认过 | 处理完 | `nil` |
   | `code` 是 1001：订单在退款，或者已经取消 | 不该确认，记一行日志，也算处理完 | `nil` |
   | `code` 是 1002：没有这个订单 | 再试也没用，直接进死信，等人查 | `ErrRejected` |
   | 连不上、超时、状态码不是 200、其他 `code` | 接口恢复后会好，原地重试，次数用完后进死信 | 其他错误 |

   `internal/module/receipt/service/event.go` 整个换成：

   ```go
   package service

   import (
   	"bytes"
   	"context"
   	"encoding/json"
   	"errors"
   	"fmt"
   	"io"
   	"net/http"

   	"github.com/qq1060656096/drugox/mvalid"
   )

   // 老商城的接口在响应里返回的 code，其他值都是接口出了故障。
   const (
   	codeOK             = 0    // 确认成功，或者早就确认过
   	codeNotConfirmable = 1001 // 订单在退款，或者已经取消
   	codeOrderNotFound  = 1002 // 没有这个订单
   )

   // maxReplyBytes 是最多读多少字节的响应。
   const maxReplyBytes = 64 << 10

   // ErrRejected 表示这条消息再试也不会成功，消费者不再重试，直接放进死信。
   var ErrRejected = errors.New("receipt: message rejected")

   // ReceiptEvent 是 topic mall.order.confirm_due 里的一条消息：这个订单到期了，该确认收货。
   // 只声明用得到的字段，其他字段会忽略。
   type ReceiptEvent struct {
   	// OrderNo 是订单号。
   	OrderNo string `json:"order_no" validate:"required"`
   }

   // HandleReceipt 处理一条消息：调用老商城的接口确认收货，返回 nil 就算处理完。
   // 同一条消息可能处理不止一次，由接口保证重复确认没有影响。
   func (s *ReceiptService) HandleReceipt(ctx context.Context, ev *ReceiptEvent) error {
   	if err := mvalid.Validate(ctx, ev); err != nil {
   		return err
   	}
   	code, msg, err := s.confirm(ctx, ev.OrderNo)
   	if err != nil {
   		return err
   	}
   	switch code {
   	case codeOK:
   		return nil
   	case codeNotConfirmable:
   		s.log.InfoContext(ctx, "receipt not confirmed", "order_no", ev.OrderNo, "reason", msg)
   		return nil
   	case codeOrderNotFound:
   		return fmt.Errorf("%w: %s: %s", ErrRejected, ev.OrderNo, msg)
   	default:
   		return fmt.Errorf("receipt: confirm %s: code %d: %s", ev.OrderNo, code, msg)
   	}
   }

   // confirm 调用接口，返回响应里的 code 和 msg。连不上、超时、状态码不是 200、响应不是约定的格式时返回错误。
   // 最多等多久由 ctx 决定，就是消费组的 handle_timeout。
   func (s *ReceiptService) confirm(ctx context.Context, orderNo string) (int, string, error) {
   	body, err := json.Marshal(map[string]string{"order_no": orderNo})
   	if err != nil {
   		return 0, "", err
   	}
   	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.cfg.URL, bytes.NewReader(body))
   	if err != nil {
   		return 0, "", err
   	}
   	req.Header.Set("Content-Type", "application/json")
   	resp, err := s.client.Do(req)
   	if err != nil {
   		return 0, "", fmt.Errorf("receipt: call the mall: %w", err)
   	}
   	defer resp.Body.Close()
   	reply, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes))
   	if err != nil {
   		return 0, "", fmt.Errorf("receipt: read the reply: %w", err)
   	}
   	if resp.StatusCode != http.StatusOK {
   		return 0, "", fmt.Errorf("receipt: the mall replied %d: %.200q", resp.StatusCode, reply)
   	}
   	var r struct {
   		Code *int   `json:"code"`
   		Msg  string `json:"msg"`
   	}
   	if err := json.Unmarshal(reply, &r); err != nil || r.Code == nil {
   		return 0, "", fmt.Errorf("receipt: unexpected reply: %.200q", reply)
   	}
   	return *r.Code, r.Msg, nil
   }
   ```

   有两处容易写错。只看状态码不够，出错时它也是 200。响应里没有 `code` 时也不能当成 0：上面用 `*int`，没有这个字段就是 nil，按故障重试。

   解码和错误的转换在 `entry/consumer.go`，生成的就能用：空消息、不是 JSON 的消息、缺订单号的消息直接进死信，不挡住后面的。

7. 生成的测试还是按原来的字段写的。`internal/module/receipt/service/event_test.go` 整个换成下面这份，它把上一步的表格逐行测一遍：

   ```go
   package service

   import (
   	"errors"
   	"log/slog"
   	"net/http"
   	"net/http/httptest"
   	"testing"

   	"github.com/stretchr/testify/assert"
   	"github.com/stretchr/testify/require"
   )

   // TestHandleReceipt 检查接口的每种结果：处理完（没有错误）、直接进死信（ErrRejected），还是重试（其他错误）。
   func TestHandleReceipt(t *testing.T) {
   	tests := []struct {
   		name             string
   		status           int
   		reply            string
   		done, deadAtOnce bool
   	}{
   		{name: "confirmed", status: 200, reply: `{"code":0,"msg":"confirmed"}`, done: true},
   		{name: "refunding", status: 200, reply: `{"code":1001,"msg":"order is refunding"}`, done: true},
   		{name: "order not found", status: 200, reply: `{"code":1002,"msg":"order not found"}`, deadAtOnce: true},
   		{name: "failure in a 200 reply", status: 200, reply: `{"code":5000,"msg":"database down"}`},
   		{name: "no code in the reply", status: 200, reply: `{"error":"database down"}`},
   		{name: "login page", status: 200, reply: `<html>please log in</html>`},
   		{name: "redirect to the login page", status: 302},
   		{name: "server error", status: 500},
   	}
   	for _, tt := range tests {
   		t.Run(tt.name, func(t *testing.T) {
   			api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
   				w.Header().Set("Location", "/login")
   				w.WriteHeader(tt.status)
   				_, _ = w.Write([]byte(tt.reply))
   			}))
   			defer api.Close()
   			svc, err := NewReceiptService(Config{URL: api.URL}, slog.New(slog.DiscardHandler))
   			require.NoError(t, err)

   			err = svc.HandleReceipt(t.Context(), &ReceiptEvent{OrderNo: "M1001"})
   			assert.Equal(t, tt.done, err == nil, "%v", err)
   			assert.Equal(t, tt.deadAtOnce, errors.Is(err, ErrRejected), "%v", err)
   		})
   	}
   }
   ```

   ```bash
   go test ./...
   ```

8. 建死信 topic 和消费组，启动消费者：

   ```bash
   go run ./cmd/app queue topic create receipt.consumer.dlq
   go run ./cmd/app queue consumer create receipt.consumer
   ```

   不要用 `make init`：它用 `--all` 建 topic，配置里的名字写错时，会在商城的 Kafka 上建出一个空的 topic。消费组建好以后写进来的消息才处理，之前的不处理。

   开两个终端，一个运行接口，一个运行消费者：

   ```bash
   go run ./tools/fakemall
   ```

   ```bash
   make consumer
   ```

9. 代替商城写几条消息：

   ```bash
   docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
     --bootstrap-server localhost:9092 --topic mall.order.confirm_due <<'JSON'
   {"order_no":"M1001","due_at":"2026-12-22T00:00:00+08:00"}
   {"order_no":"M1001","due_at":"2026-12-22T00:00:00+08:00"}
   {"order_no":"M1002","due_at":"2026-12-22T00:00:00+08:00"}
   {"order_no":"M1009","due_at":"2026-12-22T00:00:00+08:00"}
   {"order_no":"M1003","due_at":"2026-12-22T00:00:00+08:00"}
   JSON
   ```

   接口的终端里，M1001 先确认、第二次是早就确认过，M1002 在退款，M1009 不存在，M1003 照常确认。消费者的日志里有 M1002 的 `receipt not confirmed`，M1009 的 `message moved to dead letter topic`。看看死信：

   ```bash
   go run ./cmd/app queue dead-letter show receipt.consumer
   ```

   `mqueue.error` 一行写着原因：`receipt: message rejected: M1009: order not found`。

10. 重放死信。假设查下来是商城漏同步了 M1009，现在补上了：在接口的终端按 Ctrl-C，再带着它启动。

    ```bash
    go run ./tools/fakemall M1009
    ```

    ```bash
    go run ./cmd/app queue dead-letter replay receipt.consumer --all
    ```

    M1009 确认成功，`queue dead-letter list` 里没有待处理的死信了。

11. 演练接口停机。停掉 `fakemall`，再写一条消息：

    ```bash
    echo '{"order_no":"M1004"}' | docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
      --bootstrap-server localhost:9092 --topic mall.order.confirm_due
    ```

    消费者的日志里是 `connection refused`，它停在这条消息上，每隔一会儿重试一次。重新启动 `fakemall`，下一次重试就成功了，消息没有丢，也没有进死信。

    停多久都不进死信由 `attempts: 10` 和 `backoff: 1s` 决定：等待时间每次翻倍，加起来约 8 分半。

12. 换成真实的 Kafka 和接口：
    - `.env` 里写上 `KAFKA_BOOTSTRAP_SERVERS` 和 `MALL_CONFIRM_URL`，先连测试环境；Kafka 要登录时，再改 `config/config.yaml` 里的 `security_protocol`。删掉 `tools/fakemall`。
    - 和商城确认两件事：重复确认同一个订单没有影响；确认前由接口检查订单的状态。消息写进 Kafka 之后，买家还可能申请退款，消费者手里的消息已经旧了。
    - 上线时照第 8 步的顺序：先建死信 topic 和消费组，再启动消费者。
    - 给 `message moved to dead letter topic` 这条日志配上告警，它表示有消息要人处理。

## 进一步了解

- **消息是“刚发货”“刚签收”，不是“已到期”**：不要在消费者里等 7 天，它会挡住同一个分区里后面的消息。先生成一个带表的模块，收到消息时把订单号和到期时间存下来，再用后台任务定时查出到期的订单调用接口，见[第 5 章](05-outbox.md)的后台任务。
- **上线前就到期的订单**：消费组建好之前的消息不处理。想把 Kafka 里还留着的都处理一遍，在建消费组之前把 `auto_offset_reset` 改成 `earliest`。
- **处理得快一点**：一个分区一次只处理一条，同时调用接口的数量最多是 topic 的分区数。接口慢时先让接口变快；增加分区会改变 key 对应的分区，要和商城商量。
- **接口长时间停机**：次数用完的消息会一条条进死信，恢复后用 `queue dead-letter replay receipt.consumer --all` 重放。知道要停很久时，直接停掉消费者，消息留在 Kafka 里，恢复后再启动，只要不超过 topic 的保留时间。
- **消费同一个项目里的消息**：`--consume` 也能用在自己的 topic 上，如 `--consume order.created`；topic 已经在配置里时不会重复加。`order` 是 `module new --with-queue` 生成的模块时，生成的事件的 `id` 和它发的一样是数字（`uint64`），不用像第 6 步那样自己改类型。
- **接替原来的消费者、只读账号、事务消息、大消息**：见 [mqueue：消费已有的 Kafka](../../mqueue/README.md#消费已有的-kafka)。

## 相关概念

- [mqueue：失败处理](../../mqueue/README.md#失败处理)：重试、`Permanent` 和次数用完以后。
- [mqueue：租户和日志](../../mqueue/README.md#租户和日志)：可以配告警的日志文字。
- [命令行：添加模块和迁移](../../cmd/drugox/README.md#添加模块和迁移)：`--consume` 和其他参数。
- [部署和运维：进程](../guides/deploy.md#进程)：消费者单独运行和扩容。

上一章：[第 7 章 上线](07-ship.md) · 下一章：[第 9 章 SaaS 起点：注册、登录和多个业务库](09-saas-shard.md)
