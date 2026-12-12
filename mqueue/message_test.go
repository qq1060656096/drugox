package mqueue

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestTruncateUTF8(t *testing.T) {
	assert.Equal(t, "abc", truncateUTF8("abc", 5), "shorter than the limit")
	assert.Equal(t, "ab", truncateUTF8("abc", 2), "ascii")
	assert.Equal(t, "h", truncateUTF8("héllo", 2), "does not cut a multi-byte character")
	assert.Equal(t, "hé", truncateUTF8("héllo", 3), "keeps a whole multi-byte character")
	assert.Equal(t, "", truncateUTF8("中文", 2), "nothing fits")
}

func TestMessageHeader(t *testing.T) {
	m := Message{Headers: []Header{{Key: "a", Value: []byte("1")}, {Key: "a", Value: []byte("2")}}}
	v, ok := m.Header("a")
	assert.True(t, ok)
	assert.Equal(t, "1", string(v), "first header with the key")
	_, ok = m.Header("b")
	assert.False(t, ok)
}

func TestMessageSize(t *testing.T) {
	assert.Equal(t, 3+2+2+3, messageSize("abc", []byte("vv"), []Header{{Key: "hk", Value: []byte("hv1")}}))
}

func TestDecodeRecordPlain(t *testing.T) {
	ts := time.Date(2026, 12, 12, 10, 0, 0, 0, time.UTC)
	r := Record{
		Topic: "orders", Partition: 2, Position: "7", Key: "k", Value: []byte("v"), Time: ts,
		Headers: []Header{{Key: "h", Value: []byte("x")}, {Key: HeaderTenant, Value: []byte("shop_1")}},
	}
	msg, o := decodeRecord(r)
	assert.Equal(t, Message{
		Key: "k", Value: []byte("v"), Headers: []Header{{Key: "h", Value: []byte("x")}}, Time: ts,
		Topic: "orders", Partition: 2, Position: "7",
	}, msg)
	assert.Equal(t, origin{tenant: "shop_1"}, o)
}

func TestForwardHeadersRoundTrip(t *testing.T) {
	ts := time.Date(2026, 12, 12, 10, 0, 0, 123456789, time.UTC)
	msg := Message{
		Key: "k", Value: []byte("v"), Headers: []Header{{Key: "h", Value: []byte("x")}}, Time: ts,
		Topic: "orders", Partition: 2, Position: "7", Attempt: 3,
	}
	long := strings.Repeat("e", MaxErrorBytes+10)
	hs := forwardHeaders(msg, origin{tenant: "shop_1"}, 3, "send_email", errors.New(long))

	retried := Record{Topic: "send_email_dlq", Partition: 0, Position: "0", Key: "k", Value: []byte("v"), Headers: hs, Time: time.Now()}
	got, o := decodeRecord(retried)
	assert.Equal(t, "orders", got.Topic, "original topic")
	assert.Equal(t, 2, got.Partition, "original partition")
	assert.Equal(t, "7", got.Position, "original position")
	assert.True(t, ts.Equal(got.Time), "original time with nanoseconds")
	assert.Equal(t, msg.Headers, got.Headers, "only business headers")
	assert.Equal(t, origin{attempts: 3, tenant: "shop_1", cause: long[:MaxErrorBytes]}, o, "dead letters keep the error")

	m := map[string]string{}
	for _, h := range hs {
		m[h.Key] = string(h.Value)
	}
	assert.Equal(t, "send_email", m[HeaderConsumer])
	assert.Len(t, m[HeaderError], MaxErrorBytes, "error is truncated")

	noDLQ := forwardHeaders(msg, origin{}, 1, "", errors.New("boom"))
	for _, h := range noDLQ {
		assert.NotContains(t, []string{HeaderConsumer, HeaderError, HeaderTenant}, h.Key, "retry headers have no consumer, error or empty tenant")
	}
}
