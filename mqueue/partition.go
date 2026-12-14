package mqueue

// murmur2 是 Kafka Java 客户端默认分区器用的哈希（org.apache.kafka.common.utils.Utils.murmur2），
// 按 int32 解释时结果和它一致。
func murmur2(data []byte) uint32 {
	const (
		seed uint32 = 0x9747b28c
		m    uint32 = 0x5bd1e995
		r           = 24
	)
	length := len(data)
	h := seed ^ uint32(length)
	n := length / 4
	for i := range n {
		i4 := i * 4
		k := uint32(data[i4]) | uint32(data[i4+1])<<8 | uint32(data[i4+2])<<16 | uint32(data[i4+3])<<24
		k *= m
		k ^= k >> r
		k *= m
		h *= m
		h ^= k
	}
	tail := data[n*4:]
	switch len(tail) {
	case 3:
		h ^= uint32(tail[2]) << 16
		fallthrough
	case 2:
		h ^= uint32(tail[1]) << 8
		fallthrough
	case 1:
		h ^= uint32(tail[0])
		h *= m
	}
	h ^= h >> 13
	h *= m
	h ^= h >> 15
	return h
}

// KeyPartition 返回 key 在 partitions 个分区里的分区号，算法同 Kafka 默认的分区器：
// toPositive(murmur2(key)) % partitions。partitions 是后端里实际的分区数，必须大于 0。
//
// 所有后端都用它给有 key 的消息定分区：分区数不变时同一个 key 永远进同一个分区，
// 和其他语言用默认分区器写同一个 Kafka topic 的程序也一致。给驱动用，业务代码用不到。
func KeyPartition(key string, partitions int) int {
	return int(murmur2([]byte(key))&0x7fffffff) % partitions
}
