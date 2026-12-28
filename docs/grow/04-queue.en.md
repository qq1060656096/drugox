# 4. Taking orders: add modules and a message queue

[简体中文](04-queue.md) | English

**What happened**: the shop starts taking orders. After an order the warehouse needs a shipment, and later there will be notifications and points. You do not want to put all of that into the order API, nor have the order code call the shipping code.

**What to do**: make orders and shipments a module each, with a queue between them. The order module only saves the order and sends a message; whoever cares about it receives it:

```text
module order (sends) ──> topic order.created ──> module shipment (receives) ──> creates a shipment
```

Four commands: add a queue to the project, generate an order module that sends messages, generate a shipment module, and let the shipment module receive the messages of the orders:

```bash
drugox queue add database
drugox module new order --with-queue
drugox module new shipment
drugox module consumer add shipment --connection main --topic order.created --group shipment.create
```

The messages are stored in SQLite. The tables of both modules with their create, read, update and delete, the sending, the receiving, the retries and the dead letters are all generated. One thing is left to write: creating the shipment when a message arrives.

## Create the shipment when a message arrives

Each order has one shipment. In this exercise the consumer is the only writer, and the shipment ID is the order ID. Avoid creating shipments manually through the generated HTTP or CLI commands, which allocate IDs from the same sequence. If you need both creation paths, add a separate unique `order_id` column.

Add this method to `internal/module/shipment/biz/shipment.go`. Two consumers can both see an empty result before either inserts a row. Let the database enforce uniqueness on insert.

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

In `data/shipment.go`, import `"gorm.io/gorm/clause"`. In `Save`, insert this block just before `if err := db.Create(&rec).Error; err != nil {`. For an explicit ID, keep the first row even if the message arrives again. Read it back so `Save` returns the stored data. Leave the generated path for ID 0 unchanged.

```go
if rec.ID != 0 {
	if err := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("shipment: create for order %d: %w", p.ID, err)
	}
	return r.FindByID(ctx, p.ID)
}
```

Keep the in-memory repository consistent. In `biz/biztest/repo.go`, replace the two lines `r.nextID++` and `c.ID = r.nextID` in `Save` with the following code. The method already holds the lock.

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

In `service/event.go`, replace `OrderCreatedEvent` and `HandleOrderCreated`.

```go
// OrderCreatedEvent is a message of the topic order.created, with only the fields used here.
type OrderCreatedEvent struct {
	ID   uint64 `json:"id" validate:"required"`
	Name string `json:"name" validate:"required"`
}

// HandleOrderCreated creates the shipment of a new order. Handling a message several times has the same result.
func (s *ShipmentService) HandleOrderCreated(ctx context.Context, ev *OrderCreatedEvent) error {
	if err := mvalid.Validate(ctx, ev); err != nil {
		return err
	}
	return s.uc.CreateShipmentForOrder(ctx, ev.ID, ev.Name)
}
```

The generated test only suits a handler that just checks the message. Replace the whole of `internal/module/shipment/service/event_test.go` with:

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

// TestHandleOrderCreated checks that a new order gets a shipment, only one for a repeated message, and that a
// message without a recipient returns an error.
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

Run the tests, then create the two tables, the topics and the consumer groups:

```bash
gofmt -w internal/module/shipment
go test ./internal/module/...
make init
```

## See it work

Restart the HTTP service, and start the consumers in another terminal:

```bash
make consumer
```

Place an order. Wait for `shipment message handled` in the consumer terminal before running the second command.

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Alice","description":"1 x Keyboard"}' localhost:8080/orders
curl -s localhost:8080/shipments/1
# {"id":1,"name":"Alice",...}
```

The order module does not know that there is a shipment module, and yet the shipment is there. The generated order has only the three fields name, description and status, too; here the name holds the buyer and the description what was bought.

## Shipping is down, ordering goes on

Press Ctrl+C in the terminal of the consumers to stop them, place another order, and look at the state of the queue:

```bash
curl -s -H 'Content-Type: application/json' -d '{"name":"Bob","description":"2 x Mouse"}' localhost:8080/orders
go run ./cmd/app queue status
# GROUP_ID         CONNECTION  LAG  DEAD_LETTERS  OLDEST_DEAD_LETTER
# order.audit      main        1    0             -
# shipment.create  main        1    0             -
```

The order succeeds as usual, and `LAG` is 1: one message is waiting in the queue. Run `make consumer` again, and a moment later the shipment has been made up for:

```bash
curl -s localhost:8080/shipments/2
# {"id":2,"name":"Bob",...}
```

Retries and dead letters cover messages that reached the queue. The generated order module saves the order and then publishes the event. If publication fails after the commit, the consumer has nothing to retry. See [the outbox example](../tutorial/05-outbox.en.md) to make that failure recoverable.

The project now has three modules and two processes: the HTTP service takes requests and sends messages, and the consumer handles the messages.

Next: [5. One instance is not enough: move to MySQL and Redis](05-scale.en.md)
