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

这里一张订单对应一张发货单，发货单 ID 就用订单 ID。练习中只让消费者建发货单。手工调用生成的 HTTP 或命令行创建接口也会分配 ID，容易占用订单的编号。需要同时支持人工建单时，单独给 `order_id` 建唯一索引。

在 `internal/module/shipment/biz/shipment.go` 末尾加上这个方法。两个消费者可能同时查到发货单还不存在，所以直接插入，让数据库用主键判重。

```go
// CreateShipmentForOrder 用订单号生成发货单。
func (uc *ShipmentUsecase) CreateShipmentForOrder(ctx context.Context, orderID uint64, name string) error {
	item, err := NewShipment(ctx, CreateShipmentParams{Name: name})
	if err != nil {
		return err
	}
	item.ID = orderID
	_, err = uc.repo.Save(ctx, item)
	return err
}
```

在 `data/shipment.go` 导入 `"gorm.io/gorm/clause"`。在 `Save` 的 `if err := db.Create(&rec).Error; err != nil {` 前面加上下面这段。明确指定 ID 时，遇到重复主键保留第一条记录，再读回实际保存的内容。ID 为 0 时仍走生成的普通新建逻辑。

```go
if rec.ID != 0 {
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("shipment: create for order %d: %w", p.ID, err)
	}
	return r.FindByID(ctx, p.ID)
}
```

内存仓储也要遵守同样的规则。在 `biz/biztest/repo.go` 的 `Save` 中，把 `r.nextID++` 和 `c.ID = r.nextID` 两行换成下面的代码。这段在已有的锁内执行。

```go
if c.ID == 0 {
	r.nextID++
	c.ID = r.nextID
} else if saved, ok := r.items[c.ID]; ok {
	return &saved, nil
} else {
	r.nextID = max(r.nextID, c.ID)
}
```

在 `service/event.go` 里替换 `OrderCreatedEvent` 和 `HandleOrderCreated`。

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
	results := make(chan error, 2)
	for range 2 {
		go func() {
			results <- svc.HandleOrderCreated(ctx, &OrderCreatedEvent{ID: 7, Name: "Alice"})
		}()
	}
	for range 2 {
		require.NoError(t, <-results)
	}
	require.NoError(t, svc.HandleOrderCreated(ctx, &OrderCreatedEvent{ID: 7, Name: "Bob"}))
	page, err := svc.ListShipment(ctx, &ListShipmentInput{})
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, uint64(7), page.Items[0].ID)
	assert.Equal(t, "Alice", page.Items[0].Name)
	assert.Error(t, svc.HandleOrderCreated(ctx, &OrderCreatedEvent{ID: 8}))
}
```

跑一遍测试，再建好两张表、topic 和消费组：

```bash
gofmt -w internal/module/shipment
go test ./internal/module/...
make init
```

## 看看效果

重启 HTTP 服务，再开一个终端启动消费者：

```bash
make consumer
```

先下单。等消费者终端出现 `shipment message handled` 后，再执行第二条命令查发货单。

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

重试和死信只处理已经进队列的消息。生成的订单模块先保存订单，再发送事件。如果保存成功、发送失败，消费者没有消息可以重试。需要补发时，参照[发件箱示例](../tutorial/05-outbox.md)。

现在的项目有三个模块、两个进程：HTTP 服务只管收请求和发消息，消费者只管处理消息。

下一步：[5. 一个实例不够了：换成 MySQL 和 Redis](05-scale.md)
