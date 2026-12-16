//drugox:file queue

package entry

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz/biztest"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/service"
)

// TestConsumer 检查消费者处理新建事件后写一行日志，处理失败时把错误交给队列，模块没 Boot 时报错。
func TestConsumer(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	svc := service.NewProductService(biz.NewProductUsecase(biztest.NewRepo()))
	h := Consumer(log, func() *service.ProductService { return svc })

	value, err := json.Marshal(service.Product{ID: 7, Name: "Pen"})
	require.NoError(t, err)
	require.NoError(t, h(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Key: "7", Value: value}}))
	assert.Contains(t, logs.String(), `msg="product created" id=7 name=Pen`)

	err = h(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte("{")}})
	assert.True(t, mqueue.IsPermanent(err), "an undecodable event goes to the dead letter queue")

	err = Consumer(log, func() *service.ProductService { return nil })(t.Context(), mqueue.TopicMessage{})
	assert.ErrorContains(t, err, "not booted")
}
