package mqueuetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"

	"github.com/qq1060656096/drugox/mqueue"
)

// MemoryDriver 是测试用的进程内驱动名，导入本包时注册。连接参数只有 store：store 相同的连接共用同一份数据，
// 模拟连到同一个后端的多个实例。分区按消费组成员的加入顺序轮流分配，成员变化时全部重新分配。
// 数据只在内存里，不清理旧消息，只给测试用。
const MemoryDriver = "memory"

func init() {
	mqueue.Register(MemoryDriver, openMemory)
}

// memOptions 是 memory 驱动的参数。
type memOptions struct {
	// Store 是存储名，必填。
	Store string `mapstructure:"store"`
}

var (
	storesMu sync.Mutex
	stores   = make(map[string]*memStore) // 存储名 → 存储
)

// openMemory 按参数打开一个连接，同名的存储只创建一次。
func openMemory(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	var o memOptions
	if err := mqueue.DecodeOptions(cfg.Options, &o); err != nil {
		return nil, err
	}
	if o.Store == "" {
		return nil, errors.New("store is required")
	}
	storesMu.Lock()
	defer storesMu.Unlock()
	s, ok := stores[o.Store]
	if !ok {
		s = &memStore{
			changed: make(chan struct{}),
			topics:  make(map[string][][]mqueue.Record),
			offsets: make(map[groupPartition]int),
			owned:   make(map[groupPartition]bool),
			members: make(map[string][]int),
			gens:    make(map[string]int),
		}
		stores[o.Store] = s
	}
	return &memConn{s: s}, nil
}

// topicPartition 是一个分区。
type topicPartition struct {
	topic     string
	partition int
}

// groupPartition 是一个消费组的一个分区。
type groupPartition struct {
	group string
	topicPartition
}

// memStore 是一份进程内的数据，用 mu 保护。
type memStore struct {
	mu      sync.Mutex
	changed chan struct{}                // 有新记录、分区被释放、成员变化时关闭并换一个新的，唤醒所有等待的人
	topics  map[string][][]mqueue.Record // topic → 分区 → 记录，位置是下标
	offsets map[groupPartition]int       // 消费组在分区上已提交的下一个位置
	owned   map[groupPartition]bool      // 正在被持有的分区
	members map[string][]int             // 消费组 → 成员 ID，按加入顺序
	gens    map[string]int               // 消费组 → 成员变化的次数
	nextID  int                          // 下一个成员 ID
}

// broadcast 唤醒所有等待的人，调用时持有 mu。
func (s *memStore) broadcast() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// memConn 是 memory 驱动的连接。
type memConn struct {
	s *memStore
}

var _ mqueue.Conn = (*memConn)(nil)

// Publish 把 records 追加到各自的分区并填好位置，topic 不存在或分区号越界时一条都不写。
func (c *memConn) Publish(ctx context.Context, records []mqueue.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, r := range records {
		parts, ok := s.topics[r.Topic]
		if !ok {
			return fmt.Errorf("topic %s does not exist", r.Topic)
		}
		if r.Partition < 0 || r.Partition >= len(parts) {
			return fmt.Errorf("topic %s has no partition %d", r.Topic, r.Partition)
		}
	}
	for i, r := range records {
		parts := s.topics[r.Topic]
		r.Headers = slices.Clone(r.Headers)
		r.Position = strconv.Itoa(len(parts[r.Partition]))
		parts[r.Partition] = append(parts[r.Partition], r)
		records[i].Position = r.Position
	}
	s.broadcast()
	return nil
}

// Consume 加入消费组，按成员的加入顺序轮流分配分区；成员变化时收回全部分区再重新分配。
func (c *memConn) Consume(ctx context.Context, opts mqueue.ConsumeOptions, fn mqueue.ClaimFunc) error {
	s := c.s
	s.mu.Lock()
	id := s.nextID
	s.nextID++
	s.members[opts.Group] = append(s.members[opts.Group], id)
	s.gens[opts.Group]++
	s.broadcast()
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.members[opts.Group] = slices.DeleteFunc(s.members[opts.Group], func(m int) bool { return m == id })
		s.gens[opts.Group]++
		s.broadcast()
		s.mu.Unlock()
	}()

	for {
		s.mu.Lock()
		mine := s.assignment(opts, id)
		gen, wait := s.gens[opts.Group], s.changed
		s.mu.Unlock()

		gctx, cancel := context.WithCancel(ctx)
		errCh := make(chan error, len(mine))
		var wg sync.WaitGroup
		for _, tp := range mine {
			wg.Go(func() {
				gp := groupPartition{group: opts.Group, topicPartition: tp}
				if !s.acquire(gctx, gp) {
					return
				}
				defer s.release(gp)
				if err := fn(gctx, s.newClaim(gp, opts.Start)); err != nil {
					errCh <- err
					cancel()
				}
			})
		}

		stop, err := false, error(nil)
	loop:
		for {
			select {
			case <-ctx.Done():
				stop = true
				break loop
			case err = <-errCh:
				stop = true
				break loop
			case <-wait:
				s.mu.Lock()
				regen := s.gens[opts.Group] != gen
				wait = s.changed
				s.mu.Unlock()
				if regen {
					break loop
				}
			}
		}
		cancel()
		wg.Wait()
		if err == nil {
			select {
			case err = <-errCh:
			default:
			}
		}
		if err != nil {
			return err
		}
		if stop {
			return nil
		}
	}
}

// assignment 返回成员 id 在消费组里分到的分区：所有订阅的分区排好序后，按成员的加入顺序轮流分配。调用时持有 mu。
func (s *memStore) assignment(opts mqueue.ConsumeOptions, id int) []topicPartition {
	members := s.members[opts.Group]
	k := slices.Index(members, id)
	var all []topicPartition
	for _, t := range slices.Sorted(slices.Values(opts.Topics)) {
		for p := range s.topics[t] {
			all = append(all, topicPartition{topic: t, partition: p})
		}
	}
	var mine []topicPartition
	for i, tp := range all {
		if i%len(members) == k {
			mine = append(mine, tp)
		}
	}
	return mine
}

// acquire 等到分区没有被别人持有后占用它，ctx 先结束时返回 false。
func (s *memStore) acquire(ctx context.Context, gp groupPartition) bool {
	for {
		s.mu.Lock()
		if !s.owned[gp] {
			s.owned[gp] = true
			s.mu.Unlock()
			return true
		}
		wait := s.changed
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-wait:
		}
	}
}

// release 释放分区。
func (s *memStore) release(gp groupPartition) {
	s.mu.Lock()
	delete(s.owned, gp)
	s.broadcast()
	s.mu.Unlock()
}

// newClaim 从已提交的位置开始读分区；没有提交过时按 start 从头或从末尾开始。
func (s *memStore) newClaim(gp groupPartition, start mqueue.Start) *memClaim {
	s.mu.Lock()
	defer s.mu.Unlock()
	next, ok := s.offsets[gp]
	if !ok && start == mqueue.StartLatest {
		next = len(s.topics[gp.topic][gp.partition])
	}
	return &memClaim{s: s, gp: gp, next: next}
}

// memClaim 是 memory 驱动分到的一个分区。
type memClaim struct {
	s    *memStore
	gp   groupPartition
	next int // 下一条要读的位置
}

func (c *memClaim) Topic() string  { return c.gp.topic }
func (c *memClaim) Partition() int { return c.gp.partition }

// Next 返回下一条记录，没有时等到有新记录或 ctx 结束。
func (c *memClaim) Next(ctx context.Context) (mqueue.Record, error) {
	for {
		if err := ctx.Err(); err != nil {
			return mqueue.Record{}, err
		}
		c.s.mu.Lock()
		part := c.s.topics[c.gp.topic][c.gp.partition]
		if c.next < len(part) {
			r := part[c.next]
			c.next++
			c.s.mu.Unlock()
			r.Headers = slices.Clone(r.Headers)
			return r, nil
		}
		wait := c.s.changed
		c.s.mu.Unlock()
		select {
		case <-ctx.Done():
			return mqueue.Record{}, ctx.Err()
		case <-wait:
		}
	}
}

// Commit 提交到 position 为止。
func (c *memClaim) Commit(_ context.Context, position string) error {
	i, err := parsePosition(position)
	if err != nil {
		return err
	}
	c.s.mu.Lock()
	c.s.offsets[c.gp] = i + 1
	c.s.mu.Unlock()
	return nil
}

// Topics 返回 topic 的实际情况。
func (c *memConn) Topics(_ context.Context, names []string) ([]mqueue.TopicStatus, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		parts, ok := c.s.topics[name]
		out[i] = mqueue.TopicStatus{Name: name, Exists: ok, Partitions: len(parts)}
	}
	return out, nil
}

// CreateTopics 建出还不存在的 topic。
func (c *memConn) CreateTopics(_ context.Context, specs []mqueue.TopicSpec) error {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	for _, spec := range specs {
		if _, ok := c.s.topics[spec.Name]; !ok {
			c.s.topics[spec.Name] = make([][]mqueue.Record, spec.Partitions)
		}
	}
	return nil
}

// Lag 返回消费组在各分区上的积压。
func (c *memConn) Lag(_ context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	var out []mqueue.PartitionLag
	for _, t := range slices.Sorted(slices.Values(topics)) {
		for p, part := range c.s.topics[t] {
			l := mqueue.PartitionLag{Topic: t, Partition: p}
			next, ok := c.s.offsets[groupPartition{group: group, topicPartition: topicPartition{topic: t, partition: p}}]
			if ok {
				l.Committed = strconv.Itoa(next - 1)
			}
			l.Lag = int64(len(part) - next)
			out = append(out, l)
		}
	}
	return out, nil
}

// Read 读分区里从 from（含）开始的最多 limit 条记录。
func (c *memConn) Read(_ context.Context, topic string, partition int, from string, limit int) ([]mqueue.Record, error) {
	start := 0
	if from != "" {
		i, err := parsePosition(from)
		if err != nil {
			return nil, err
		}
		start = i
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	part, err := c.s.partition(topic, partition)
	if err != nil {
		return nil, err
	}
	var out []mqueue.Record
	for i := start; i < len(part) && len(out) < limit; i++ {
		r := part[i]
		r.Headers = slices.Clone(r.Headers)
		out = append(out, r)
	}
	return out, nil
}

// CommitOffset 把消费组在分区上的提交位置设为 position。
func (c *memConn) CommitOffset(_ context.Context, group, topic string, partition int, position string) error {
	i, err := parsePosition(position)
	if err != nil {
		return err
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if _, err := c.s.partition(topic, partition); err != nil {
		return err
	}
	c.s.offsets[groupPartition{group: group, topicPartition: topicPartition{topic: topic, partition: partition}}] = i + 1
	return nil
}

// partition 返回 topic 的分区 partition 里的记录，topic 不存在或分区号越界时返回错误。调用时持有 mu。
func (s *memStore) partition(topic string, partition int) ([]mqueue.Record, error) {
	parts, ok := s.topics[topic]
	if !ok {
		return nil, fmt.Errorf("topic %s does not exist", topic)
	}
	if partition < 0 || partition >= len(parts) {
		return nil, fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	return parts[partition], nil
}

// parsePosition 解析位置，即记录在分区里的下标。
func parsePosition(position string) (int, error) {
	i, err := strconv.Atoi(position)
	if err != nil || i < 0 {
		return 0, fmt.Errorf("invalid position %q", position)
	}
	return i, nil
}

// Close 不做任何事，数据留在存储里给同名的其他连接用。
func (c *memConn) Close() error { return nil }
