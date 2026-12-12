package mqueue

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMurmur2(t *testing.T) {
	// 期望值来自 Kafka 的 UtilsTest.testMurmur2，和 Java 客户端的默认分区器一致
	cases := map[string]int32{
		"21":                         -973932308,
		"foobar":                     -790332482,
		"a-little-bit-long-string":   -985981536,
		"a-little-bit-longer-string": -1486304829,
		"lkjh234lh9fiuh90y23oiuhsafujhadof229phr9h19h89h8": -58897971,
		"abc": 479470107,
	}
	for in, want := range cases {
		t.Run(in, func(t *testing.T) {
			assert.Equal(t, want, int32(murmur2([]byte(in))))
		})
	}
}

func TestKeyPartition(t *testing.T) {
	// "21" 的哈希是负数，toPositive 后是 1173551340
	assert.Equal(t, 0, keyPartition("21", 3))
	assert.Equal(t, 3, keyPartition("21", 7))
	for _, key := range []string{"a", "order:1001", "中文"} {
		p := keyPartition(key, 12)
		assert.GreaterOrEqual(t, p, 0, "partition of %s", key)
		assert.Less(t, p, 12, "partition of %s", key)
		assert.Equal(t, p, keyPartition(key, 12), "same key, same partition")
	}
}

func TestTopicPartitionWithoutKey(t *testing.T) {
	tp := &Topic{name: "orders", partitions: 3}
	var got []int
	for range 6 {
		got = append(got, tp.partition(""))
	}
	assert.Equal(t, []int{0, 1, 2, 0, 1, 2}, got, "messages without key go to every partition in turn")
}
