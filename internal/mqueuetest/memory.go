package mqueuetest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/mqueue"
)

// MemoryDriver 是测试用的进程内驱动名，导入本包时注册。连接参数只有 store：store 相同的连接共用同一份数据，
// 模拟连到同一个后端的多个进程。生产者没有自己的参数。topic 名、消费组 ID 里不可以有 '/'（用来测驱动对名字的校验）。
// 分区按成员加入的顺序轮流分配，成员变化时全部重新分配。数据只在内存里，不按保留时间清理，只给测试用。
const MemoryDriver = "memory"

// FailNext 可以让它失败的操作。
const (
	// OpSend 是 Conn.Send。
	OpSend = "send"
	// OpSendDeadLetter 是 Conn.SendDeadLetter。
	OpSendDeadLetter = "send_dead_letter"
	// OpCommit 是 Claim.Commit。
	OpCommit = "commit"
	// OpTopics 是 Conn.Topics。
	OpTopics = "topics"
)

func init() {
	mqueue.Register(MemoryDriver, memoryDriver{})
}

// FailNext 让名为 store 的存储上接下来的 n 次 op 操作返回 err，用来测后端出错时的行为。n 为 0 时取消。
func FailNext(store, op string, n int, err error) {
	s := openStore(store)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.faults[op] = &fault{n: n, err: err}
}

// memOptions 是 memory 驱动的连接参数。
type memOptions struct {
	// Store 是存储名，必填。
	Store string `mapstructure:"store"`
}

// memoryDriver 实现 mqueue.Driver。
type memoryDriver struct{}

// ValidateConnection 实现 mqueue.Driver。
func (memoryDriver) ValidateConnection(options map[string]any) error {
	var o memOptions
	err := mqueue.DecodeOptions(options, &o)
	if o.Store == "" {
		err = errors.Join(errors.New("store: required"), err)
	}
	return err
}

// ValidateProducer 实现 mqueue.Driver：生产者没有自己的参数。
func (memoryDriver) ValidateProducer(options map[string]any) error {
	return mqueue.DecodeOptions(options, &struct{}{})
}

// ValidateTopic 实现 mqueue.Driver。
func (memoryDriver) ValidateTopic(name string) error { return validateName(name) }

// ValidateGroup 实现 mqueue.Driver。
func (memoryDriver) ValidateGroup(id string) error { return validateName(id) }

// validateName 是 memory 驱动对名字的限制。
func validateName(name string) error {
	if strings.Contains(name, "/") {
		return fmt.Errorf("invalid name %q, must not contain '/'", name)
	}
	return nil
}

// Open 实现 mqueue.Driver。
func (memoryDriver) Open(cfg mqueue.DriverConfig) (mqueue.Conn, error) {
	var o memOptions
	if err := mqueue.DecodeOptions(cfg.Options, &o); err != nil {
		return nil, err
	}
	c := &memConn{s: openStore(o.Store), producers: make(map[string]bool, len(cfg.Producers))}
	for _, p := range cfg.Producers {
		c.producers[p.Name] = true
	}
	return c, nil
}

var (
	storesMu sync.Mutex
	stores   = make(map[string]*memStore) // 存储名 → 存储
)

// openStore 返回名为 name 的存储，同名的只创建一次。
func openStore(name string) *memStore {
	storesMu.Lock()
	defer storesMu.Unlock()
	s, ok := stores[name]
	if !ok {
		s = &memStore{
			changed: make(chan struct{}),
			topics:  make(map[string]*memTopic),
			offsets: make(map[groupPartition]int64),
			groups:  make(map[string]*memGroup),
			faults:  make(map[string]*fault),
		}
		stores[name] = s
	}
	return s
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

// fault 是 FailNext 设置的故障。
type fault struct {
	n   int
	err error
}

// memTopic 是一个 topic：每个分区一个记录的列表，记录的 offset 就是它在列表里的下标。
type memTopic struct {
	retention  time.Duration
	partitions [][]mqueue.Record
}

// memMember 是消费组的一个成员。
type memMember struct {
	topics []string
}

// memGroup 是一个消费组。
type memGroup struct {
	members []*memMember                  // 按加入的顺序
	gen     int                           // 成员每变化一次加 1
	owners  map[topicPartition]*memMember // 分区 → 正在处理它的成员
}

// memStore 是一份进程内的数据，用 mu 保护。
type memStore struct {
	mu      sync.Mutex
	changed chan struct{} // 有新记录、分区被释放、成员变化时关闭并换一个新的，唤醒所有等待的人
	topics  map[string]*memTopic
	offsets map[groupPartition]int64 // 提交的位置：下一条要读的 offset
	groups  map[string]*memGroup
	faults  map[string]*fault
	next    int // 没有 key 的记录轮流写入的分区计数
}

// notify 唤醒所有等待数据变化的人，调用时要持有 mu。
func (s *memStore) notify() {
	close(s.changed)
	s.changed = make(chan struct{})
}

// fail 返回 FailNext 给 op 设置的错误，没有时返回 nil。调用时要持有 mu。
func (s *memStore) fail(op string) error {
	f := s.faults[op]
	if f == nil || f.n <= 0 {
		return nil
	}
	f.n--
	return f.err
}

// assigned 返回消费组 g 的成员 m 现在分到的分区：所有成员订阅的分区排好序后，轮流分给订阅了它的成员。
// 调用时要持有 mu。
func (s *memStore) assigned(g *memGroup, m *memMember) []topicPartition {
	var topics []string
	for _, mm := range g.members {
		topics = append(topics, mm.topics...)
	}
	slices.Sort(topics)
	topics = slices.Compact(topics)
	var mine []topicPartition
	i := 0
	for _, t := range topics {
		var subs []*memMember
		for _, mm := range g.members {
			if slices.Contains(mm.topics, t) {
				subs = append(subs, mm)
			}
		}
		mt := s.topics[t]
		if mt == nil {
			continue
		}
		for p := range mt.partitions {
			if subs[i%len(subs)] == m {
				mine = append(mine, topicPartition{t, p})
			}
			i++
		}
	}
	return mine
}

// memConn 实现 mqueue.Conn。
type memConn struct {
	s         *memStore
	producers map[string]bool
}

// Send 实现 mqueue.Conn。
func (c *memConn) Send(ctx context.Context, producer string, records []mqueue.Record) error {
	if !c.producers[producer] {
		return fmt.Errorf("producer %q is not configured", producer)
	}
	return c.send(ctx, OpSend, records)
}

// SendDeadLetter 实现 mqueue.Conn。
func (c *memConn) SendDeadLetter(ctx context.Context, records []mqueue.Record) error {
	return c.send(ctx, OpSendDeadLetter, records)
}

// send 写入 records，op 是 FailNext 用的操作名。
func (c *memConn) send(ctx context.Context, op string, records []mqueue.Record) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail(op); err != nil {
		return err
	}
	for _, r := range records {
		if s.topics[r.Topic] == nil {
			return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, r.Topic)
		}
	}
	now := time.Now()
	for i := range records {
		r := &records[i]
		t := s.topics[r.Topic]
		if r.Key != "" {
			r.Partition = mqueue.KeyPartition(r.Key, len(t.partitions))
		} else {
			r.Partition = s.next % len(t.partitions)
			s.next++
		}
		r.Offset = int64(len(t.partitions[r.Partition]))
		r.Time = now
		stored := *r
		stored.Value = slices.Clone(r.Value)
		stored.Headers = slices.Clone(r.Headers)
		t.partitions[r.Partition] = append(t.partitions[r.Partition], stored)
	}
	s.notify()
	return nil
}

// Consume 实现 mqueue.Conn。
func (c *memConn) Consume(ctx context.Context, opts mqueue.ConsumeOptions, fn mqueue.ClaimFunc) error {
	s := c.s
	s.mu.Lock()
	for _, t := range opts.Topics {
		if s.topics[t] == nil {
			s.mu.Unlock()
			return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, t)
		}
	}
	g := s.groups[opts.GroupID]
	if g == nil {
		g = &memGroup{owners: make(map[topicPartition]*memMember)}
		s.groups[opts.GroupID] = g
	}
	me := &memMember{topics: slices.Clone(opts.Topics)}
	g.members = append(g.members, me)
	g.gen++
	s.notify()
	s.mu.Unlock()

	defer func() { // 离开消费组
		s.mu.Lock()
		g.members = slices.DeleteFunc(g.members, func(m *memMember) bool { return m == me })
		g.gen++
		s.notify()
		s.mu.Unlock()
	}()

	for {
		// 等分给自己的分区都被别的成员交出来，然后占住
		var mine []topicPartition
		var gen int
		for {
			s.mu.Lock()
			gen = g.gen
			mine = s.assigned(g, me)
			free := true
			for _, tp := range mine {
				if o := g.owners[tp]; o != nil && o != me {
					free = false
				}
			}
			if free {
				for _, tp := range mine {
					g.owners[tp] = me
				}
				s.mu.Unlock()
				break
			}
			ch := s.changed
			s.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil
			case <-ch:
			}
		}

		cctx, cancel := context.WithCancel(ctx)
		errc := make(chan error, len(mine))
		claims := make([]*memClaim, len(mine))
		var wg sync.WaitGroup
		for i, tp := range mine {
			cl := c.newClaim(opts, tp)
			claims[i] = cl
			wg.Go(func() {
				if err := fn(cctx, cl); err != nil {
					errc <- err
				}
			})
		}

		// 等到停止、成员变化或处理出错
		var ferr error
	wait:
		for {
			s.mu.Lock()
			moved := g.gen != gen
			ch := s.changed
			s.mu.Unlock()
			if moved {
				break
			}
			select {
			case <-ctx.Done():
				break wait
			case ferr = <-errc:
				break wait
			case <-ch:
			}
		}
		cancel()
		wg.Wait()
		if ferr == nil {
			select {
			case ferr = <-errc:
			default:
			}
		}

		s.mu.Lock()
		for i, tp := range mine {
			claims[i].revoked = true
			if g.owners[tp] == me {
				delete(g.owners, tp)
			}
		}
		s.notify()
		s.mu.Unlock()

		if ferr != nil {
			return ferr
		}
		if ctx.Err() != nil {
			return nil
		}
	}
}

// newClaim 创建分区 tp 的 Claim，从提交的位置开始；没有提交过时按 opts.AutoOffsetReset。
func (c *memConn) newClaim(opts mqueue.ConsumeOptions, tp topicPartition) *memClaim {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	pos, ok := s.offsets[groupPartition{opts.GroupID, tp}]
	if !ok && opts.AutoOffsetReset == mqueue.OffsetLatest {
		pos = int64(len(s.topics[tp.topic].partitions[tp.partition]))
	}
	return &memClaim{s: s, group: opts.GroupID, tp: tp, pos: pos}
}

// memClaim 实现 mqueue.Claim。
type memClaim struct {
	s       *memStore
	group   string
	tp      topicPartition
	pos     int64 // 下一条要读的 offset，只有处理这个分区的 goroutine 读写
	revoked bool  // 分区已经被收回，用 s.mu 保护
}

// Topic 实现 mqueue.Claim。
func (c *memClaim) Topic() string { return c.tp.topic }

// Partition 实现 mqueue.Claim。
func (c *memClaim) Partition() int { return c.tp.partition }

// Next 实现 mqueue.Claim。
func (c *memClaim) Next(ctx context.Context) (mqueue.Record, error) {
	for {
		if err := ctx.Err(); err != nil {
			return mqueue.Record{}, err
		}
		c.s.mu.Lock()
		recs := c.s.topics[c.tp.topic].partitions[c.tp.partition]
		if c.pos < int64(len(recs)) {
			r := recs[c.pos]
			c.pos++
			c.s.mu.Unlock()
			return r, nil
		}
		ch := c.s.changed
		c.s.mu.Unlock()
		select {
		case <-ctx.Done():
			return mqueue.Record{}, ctx.Err()
		case <-ch:
		}
	}
}

// Commit 实现 mqueue.Claim。
func (c *memClaim) Commit(ctx context.Context, next int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.s.mu.Lock()
	defer c.s.mu.Unlock()
	if err := c.s.fail(OpCommit); err != nil {
		return err
	}
	if c.revoked {
		return errors.New("partition is no longer owned by this member")
	}
	c.s.offsets[groupPartition{c.group, c.tp}] = next
	return nil
}

// Topics 实现 mqueue.Conn。
func (c *memConn) Topics(_ context.Context, names []string) ([]mqueue.TopicStatus, error) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.fail(OpTopics); err != nil {
		return nil, err
	}
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		out[i] = mqueue.TopicStatus{Name: name}
		if t := s.topics[name]; t != nil {
			out[i] = mqueue.TopicStatus{Name: name, Exists: true, Partitions: len(t.partitions), Retention: t.retention}
		}
	}
	return out, nil
}

// CreateTopic 实现 mqueue.Conn。
func (c *memConn) CreateTopic(_ context.Context, spec mqueue.TopicSpec) (bool, error) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.topics[spec.Name] != nil {
		return false, nil
	}
	s.topics[spec.Name] = &memTopic{retention: spec.Retention, partitions: make([][]mqueue.Record, spec.Partitions)}
	s.notify()
	return true, nil
}

// InitOffsets 实现 mqueue.Conn。
func (c *memConn) InitOffsets(_ context.Context, group string, topics []string, reset mqueue.OffsetReset) (int, error) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, name := range topics {
		t := s.topics[name]
		if t == nil {
			return n, fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name)
		}
		for p, recs := range t.partitions {
			gp := groupPartition{group, topicPartition{name, p}}
			if _, ok := s.offsets[gp]; ok {
				continue
			}
			var pos int64
			if reset == mqueue.OffsetLatest {
				pos = int64(len(recs))
			}
			s.offsets[gp] = pos
			n++
		}
	}
	return n, nil
}

// Lag 实现 mqueue.Conn。
func (c *memConn) Lag(_ context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []mqueue.PartitionLag
	for _, name := range slices.Sorted(slices.Values(topics)) {
		t := s.topics[name]
		if t == nil {
			return nil, fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name)
		}
		for p, recs := range t.partitions {
			l := mqueue.PartitionLag{Topic: name, Partition: p, Committed: -1, Lag: int64(len(recs))}
			if pos, ok := s.offsets[groupPartition{group, topicPartition{name, p}}]; ok {
				l.Committed = pos
				l.Lag = max(int64(len(recs))-pos, 0)
			}
			out = append(out, l)
		}
	}
	return out, nil
}

// Read 实现 mqueue.Conn。
func (c *memConn) Read(_ context.Context, topic string, partition int, from int64, limit int) ([]mqueue.Record, error) {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.topics[topic]
	if t == nil {
		return nil, fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, topic)
	}
	if partition < 0 || partition >= len(t.partitions) {
		return nil, fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	recs := t.partitions[partition]
	from = min(max(from, 0), int64(len(recs)))
	end := min(from+int64(limit), int64(len(recs)))
	return slices.Clone(recs[from:end]), nil
}

// CommitOffset 实现 mqueue.Conn。
func (c *memConn) CommitOffset(_ context.Context, group, topic string, partition int, next int64) error {
	s := c.s
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.topics[topic]
	if t == nil {
		return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, topic)
	}
	if partition < 0 || partition >= len(t.partitions) {
		return fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	s.offsets[groupPartition{group, topicPartition{topic, partition}}] = next
	return nil
}

// Close 实现 mqueue.Conn。
func (c *memConn) Close() error { return nil }
