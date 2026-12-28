# 4. 开始接单：加模块和消息队列

简体中文 | [English](04-queue.en.md)

**遇到了什么**：小店开始接单了。下单以后要给仓库一张发货单，以后还会有通知、积分；不想把这些都塞进下单的接口里，也不想让订单的代码去调发货的代码。

**怎么做**：订单和发货各做一个模块，中间隔着一个队列。订单模块只管保存订单、发一条消息，谁关心谁来收：

```text
order 模块（发）──> topic order.created ──> shipment 模块（收）──> 建发货单
```

四条命令：给项目加上队列，生成发消息的订单模块，生成发货模块，再让发货模块收订单的消息：

```bash
drugox queue add database
drugox module new order --with-queue
drugox module new shipment
drugox module consumer add shipment --connection main --topic order.created --group shipment.create
```

消息存在 SQLite 里。两个模块的表和增删改查、发消息、收消息、重试和死信都生成好了，只剩一件事要写：收到消息后建发货单。

## 收到消息后建发货单

在 `internal/module/shipment/biz/shipment.go` 的最后加一个方法：

```go
// CreateShipmentForOrder 给订单 orderID 建一张发货单，收货人是 name。发货单的 ID 就用订单的 ID：
// 已经建过时什么都不做，所以同一条消息处理几次，也只有一张发货单。
func (uc *ShipmentUsecase) CreateShipmentForOrder(ctx context.Context, orderID uint64, name string) error {
	if _, err := uc.repo.FindByID(ctx, orderID); !errors.Is(err, ErrNotFound) {
		return err // nil 是已经建过，其他是查的时候出了错
	}
	item, err := NewShipment(ctx, CreateShipmentParams{Name: name})
	if err != nil {
		return err
	}
	item.ID = orderID
	_, err = uc.repo.Save(ctx, item)
	return err
}
```

`internal/module/shipment/service/event.go` 里，把 `OrderCreatedEvent` 和 `HandleOrderCreated` 换成：

```go
// OrderCreatedEvent 是 topic order.created 里一条消息的内容，只声明用得到的字段。
type OrderCreatedEvent struct {
	ID   uint64 `json:"id" validate:"required"`
	Name string `json:"name" validate:"required"`
}

// HandleOrderCreated 给新订单建一张发货单。同一条消息处理几次，结果都一样。
func (s *ShipmentService) HandleOrderCreated(ctx context.Context, ev *OrderCreatedEvent) error {
	if err := mvalid.Validate(ctx, ev); err != nil {
		return err
	}
	return s.uc.CreateShipmentForOrder(ctx, ev.ID, ev.Name)
}
```

生成的测试只适合“只检查消息”的写法，把 `internal/module/shipment/service/event_test.go` 整个换成：

```go
package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"shop/internal/infra/idbtest"
	"shop/internal/module/shipment/biz"
	"shop/internal/module/shipment/data"
)

// TestHandleOrderCreated 检查新订单有了发货单，重复的消息只建一张，缺收货人的消息返回错误。
func TestHandleOrderCreated(t *testing.T) {
	_, db := idbtest.Open(t)
	ctx := mdb.Default.WithDB(t.Context(), db)
	svc := NewShipmentService(biz.NewShipmentUsecase(data.NewShipmentRepo()))
	for range 2 {
		require.NoError(t, svc.HandleOrderCreated(ctx, &OrderCreatedEvent{ID: 7, Name: "Alice"}))
	}
	page, err := svc.ListShipment(ctx, &ListShipmentInput{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, uint64(7), page.Items[0].ID)
	assert.Error(t, svc.HandleOrderCreated(ctx, &OrderCreatedEvent{ID: 8}))
}
```

跑一遍测试，再建好两张表、topic 和消费组：

```bash
go test ./internal/module/...
make init
```

## 看看效果

重启 HTTP 服务，再开一个终端启动消费者：

```bash
make consumer
```

下一单，过一会儿查发货单：

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Alice","description":"1 x Keyboard"}' localhost:8080/orders
curl -s localhost:8080/shipments/1
# {"id":1,"name":"Alice",...}
```

订单模块不知道有发货模块，发货单却建好了。生成的订单也只有名称、描述、状态三个字段，这里用名称记买家、描述记买了什么。

## 发货这边停了，下单不受影响

在消费者的终端按 Ctrl+C 停掉它，再下一单，看队列的状态：

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Bob","description":"2 x Mouse"}' localhost:8080/orders
go run ./cmd/app queue status
# GROUP_ID         CONNECTION  LAG  DEAD_LETTERS  OLDEST_DEAD_LETTER
# order.audit      main        1    0             -
# shipment.create  main        1    0             -
```

下单照常成功，`LAG` 是 1：有一条消息在队列里等着。再运行 `make consumer`，过一会儿发货单就补上了：

```bash
curl -s localhost:8080/shipments/2
# {"id":2,"name":"Bob",...}
```

处理出错时会自动重试，一直不成功的进死信，不挡住后面的消息，也不会丢，见[教程第 3 章](../tutorial/03-queue.md)。

现在的项目有三个模块、两个进程：HTTP 服务只管收请求和发消息，消费者只管处理消息。

下一步：[5. 一个实例不够了：换成 MySQL 和 Redis](05-scale.md)
