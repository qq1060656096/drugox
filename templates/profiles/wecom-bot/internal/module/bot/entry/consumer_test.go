package entry

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"

	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/infra/iwecom"
	"github.com/qq1060656096/drugox/templates/profiles/wecom-bot/internal/module/bot/service"
)

// TestConsumerUndecodable 检查无法解码的消息直接丢弃，不调用 service。
func TestConsumerUndecodable(t *testing.T) {
	c := NewConsumer(func() *service.BotService { panic("service must not be called") })
	err := c.Question(t.Context(), mqueue.TopicMessage{Message: mqueue.Message{Value: []byte(`"not an object"`)}})
	require.True(t, mqueue.IsPermanent(err), "%v", err)
}

// TestConsumeError 检查地址过期、企业微信拒绝时不再重试，其他错误原样返回，由队列重试。
func TestConsumeError(t *testing.T) {
	assert.True(t, mqueue.IsPermanent(consumeError(service.ErrExpired)))
	assert.True(t, mqueue.IsPermanent(consumeError(&iwecom.APIError{Code: 60140, Msg: "used"})))
	down := errors.New("network down")
	assert.Equal(t, down, consumeError(down))
	assert.NoError(t, consumeError(nil))
}
