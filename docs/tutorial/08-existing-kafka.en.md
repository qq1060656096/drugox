# Chapter 8 Connecting a legacy system: consuming an existing Kafka

[简体中文](08-existing-kafka.md) | English

An old mall needs automatic receipt confirmation: when a buyer never clicks "confirm receipt", the system confirms the order once it is due. The mall already has a scheduled job that picks the orders due each day and writes one message per order to an existing Kafka, and an API that confirms a receipt, on the internal network only. Only the part between Kafka and the API is missing. This chapter starts from an empty project and builds a process that does nothing but consume messages, without changing a line of the mall's code.

This chapter does not continue the library and can be read on its own. Skip it if you have no legacy system to connect.

## Goal

- Generate a module that only consumes messages, in an empty project, for a topic another system writes to an existing Kafka.
- Call an internal API for each message, and tell results that finish the message from those to retry and those that go straight to the dead letters.
- Lose no messages while the API is down, and carry on once it is back.

## Prerequisites

- The command line and the C compiler installed in chapter 1.
- A rough idea of the consumer groups, retries and dead letters of chapter 3.
- Docker, to start a Kafka in place of the mall's. Not needed if you have a Kafka in a test environment.

## Steps

1. Generate an empty project and start Kafka:

   ```bash
   drugox new mall-worker --queue kafka --commands queue,config,version --mod-path example.com/mall-worker
   cd mall-worker
   cp .env.example .env
   make up
   ```

   Without `--profile` this uses the default profile, `empty`: an empty project with no business modules and one business database. With `--commands`, the built program has only these commands. There is no `serve`, so it has no HTTP port: it is just a consumer.

   Then create a topic, in place of the one the mall has had all along:

   ```bash
   docker compose exec kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 \
     --create --topic mall.order.confirm_due --partitions 6
   ```

   With a Kafka in a test environment, skip `make up` and the topic, and set `KAFKA_BOOTSTRAP_SERVERS` in `.env` to its address.

2. Generate the consumer module. `--consume` takes the existing topic:

   ```bash
   go tool drugox module new receipt --consume mall.order.confirm_due
   ```

   It generates only a consumer, without a table, a migration or an API:

   ```text
   internal/module/receipt/
     module.go             wiring: Boot creates the service, Consumers gives the consumer group its handler
     entry/consumer.go     decodes messages into events of the service, turns errors into retries or dead letters
     service/receipt.go    ReceiptService, holds the configuration and the HTTP client
     service/event.go      the fields of a message, and what to do with it
   ```

   It also registers the module in `cmd/app/main.go` and adds three things to the `queue` section of `config/config.yaml`:
   - topic `mall.order.confirm_due`: only declares that the app uses it; the one in Kafka is never changed;
   - consumer group `receipt.consumer`: a new group, which does not affect the mall's own consumers. `auto_offset_reset: latest` means only messages from now on are handled;
   - dead letter topic `receipt.consumer.dlq`: where messages that cannot be handled go.

3. Match the configuration to the actual topic:

   ```bash
   go run ./cmd/app queue topic list mall.order.confirm_due
   ```

   ```text
   NAME                    CONNECTION  PARTITIONS  RETENTION  ACTUAL_PARTITIONS  ACTUAL_RETENTION  STATUS
   mall.order.confirm_due  main        3           168h       6                  168h              partitions_mismatch
   ```

   It shows the actual number of partitions, so the address and the name are right; with a wrong name the status is `missing`, with a wrong address it cannot connect. The topic has 6 partitions while the generated configuration says 3: set its `partitions` in `config/config.yaml` to 6, and `retention` to the actual one too. A mismatch does not affect consuming, but later you could not tell from the status whether something is wrong.

4. Prepare an API. While the real one is out of reach, a small program stands in for it. Create `tools/fakemall/main.go`:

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

   The comments are in Chinese because the project's conventions ask for Chinese comments. Like many old APIs, it replies with status 200 even when something is wrong: you have to look at `code` in the reply.

5. Put the API's address in the configuration. Add a `receipt` section at the end of `config/config.yaml`; the name of the section is the name of the module:

   ```yaml
   # 自动确认收货（receipt 模块）
   receipt:
     url: "${MALL_CONFIRM_URL:-http://127.0.0.1:18081/internal/orders/confirm-receipt}"  # 老商城的确认收货接口，真实的地址写在 .env 里
   ```

   Replace `internal/module/receipt/service/receipt.go` with:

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

   Replace `Boot` in `internal/module/receipt/module.go` with:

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

6. Write what to do with a message. First decide how to handle each result of the API:

   | Result | What to do | The code returns |
   | --- | --- | --- |
   | `code` is 0: confirmed, or confirmed before | done | `nil` |
   | `code` is 1001: the order is being refunded or was cancelled | it should not be confirmed; log a line, also done | `nil` |
   | `code` is 1002: no such order | retrying does not help; straight to the dead letters, for someone to look into | `ErrRejected` |
   | cannot connect, timeout, status other than 200, any other `code` | works again once the API is back; retry in place, dead letter when the attempts run out | any other error |

   Replace `internal/module/receipt/service/event.go` with:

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

   Two things are easy to get wrong. The status code is not enough, because it is 200 for errors too. And a reply without `code` must not count as 0: the code above uses `*int`, which stays nil when the field is missing, and retries it as a failure.

   Decoding and turning errors into retries or dead letters is in `entry/consumer.go`, which works as generated: empty messages, messages that are not JSON and messages without an order number go straight to the dead letters and do not block the ones behind them.

7. The generated test still uses the original fields. Replace `internal/module/receipt/service/event_test.go` with the one below, which tests the table of the previous step row by row:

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

8. Create the dead letter topic and the consumer group, then start the consumer:

   ```bash
   go run ./cmd/app queue topic create receipt.consumer.dlq
   go run ./cmd/app queue consumer create receipt.consumer
   ```

   Do not use `make init`: it creates topics with `--all`, so a wrong name in the configuration would create an empty topic in the mall's Kafka. Only messages written after the consumer group is created are handled.

   Open two terminals, one for the API and one for the consumer:

   ```bash
   go run ./tools/fakemall
   ```

   ```bash
   make consumer
   ```

9. Write a few messages in place of the mall:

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

   In the API's terminal M1001 is confirmed, then already confirmed the second time, M1002 is being refunded, M1009 does not exist, and M1003 is confirmed as usual. The consumer's log has `receipt not confirmed` for M1002 and `message moved to dead letter topic` for M1009. Look at the dead letter:

   ```bash
   go run ./cmd/app queue dead-letter show receipt.consumer
   ```

   The `mqueue.error` line has the reason: `receipt: message rejected: M1009: order not found`.

10. Replay the dead letter. Suppose it turns out that the mall had failed to sync M1009 and has fixed that: press Ctrl-C in the API's terminal and start it again with the order.

    ```bash
    go run ./tools/fakemall M1009
    ```

    ```bash
    go run ./cmd/app queue dead-letter replay receipt.consumer --all
    ```

    M1009 is confirmed, and `queue dead-letter list` shows nothing pending.

11. Rehearse an outage of the API. Stop `fakemall` and write another message:

    ```bash
    echo '{"order_no":"M1004"}' | docker compose exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
      --bootstrap-server localhost:9092 --topic mall.order.confirm_due
    ```

    The consumer's log has `connection refused`: it stays on this message and retries it every now and then. Start `fakemall` again and the next retry succeeds; the message was neither lost nor moved to the dead letters.

    How long the API can be down before messages become dead letters depends on `attempts: 10` and `backoff: 1s`: the wait doubles each time, about 8.5 minutes in total.

12. Switch to the real Kafka and API:
    - Set `KAFKA_BOOTSTRAP_SERVERS` and `MALL_CONFIRM_URL` in `.env`, connecting to the test environment first; if Kafka needs a login, also change `security_protocol` in `config/config.yaml`. Delete `tools/fakemall`.
    - Agree on two things with the mall: confirming the same order again changes nothing, and the API checks the state of the order before confirming. A buyer can still ask for a refund after the message is written to Kafka, so what the consumer holds may be out of date.
    - Go live in the order of step 8: create the dead letter topic and the consumer group first, then start the consumer.
    - Set an alert on the log line `message moved to dead letter topic`: it means a message needs someone's attention.

## Expand your understanding

- **The message means "just shipped" or "just delivered", not "due"**: do not wait 7 days in the consumer, which would block the messages behind it in the same partition. Generate a module with a table first, save the order number and the due time when a message arrives, and let a background job find the due orders and call the API; see the background jobs of [chapter 5](05-outbox.en.md).
- **Orders that were due before you went live**: messages written before the consumer group was created are not handled. To handle everything Kafka still keeps, set `auto_offset_reset` to `earliest` before creating the group.
- **Handling messages faster**: a partition handles one message at a time, so at most as many API calls run at once as the topic has partitions. If the API is slow, make it faster first; adding partitions changes which partition a key goes to, so agree on it with the mall.
- **A long outage of the API**: messages that run out of attempts become dead letters one after another; replay them with `queue dead-letter replay receipt.consumer --all` once it is back. If you know it will be long, stop the consumer: the messages stay in Kafka until you start it again, as long as the topic keeps them.
- **Consuming messages of the same project**: `--consume` also works for your own topics, e.g. `--consume order.created`; a topic already in the configuration is not added twice. When `order` is a module generated by `module new --with-queue`, the `id` of the generated event is a number (`uint64`), as `order` sends it, so you need not change its type yourself as in step 6.
- **Taking over from an existing consumer, read-only accounts, transactional messages, large messages**: see [mqueue: consuming an existing Kafka](../../mqueue/README.md#消费已有的-kafka) (in Chinese).

## Related concepts

- [mqueue: failure handling](../../mqueue/README.md#失败处理) (in Chinese): retries, `Permanent` and what happens when the attempts run out.
- [mqueue: tenants and logs](../../mqueue/README.md#租户和日志) (in Chinese): the log lines you can alert on.
- [Command line: adding modules and migrations](../../cmd/drugox/README.md#添加模块和迁移) (in Chinese): `--consume` and the other flags.
- [Deployment and operations: processes](../guides/deploy.md#进程) (in Chinese): running and scaling consumers on their own.

Previous: [Chapter 7 Going live](07-ship.en.md) · Next: [Chapter 9 A SaaS starter: sign-up, login and several business databases](09-saas-shard.en.md)
