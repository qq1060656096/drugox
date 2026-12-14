package database

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"log/slog"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
)

const (
	// releaseTimeout 是停止时释放分区锁、退出消费组的超时，这时 Consume 的 ctx 已经结束。
	releaseTimeout = 10 * time.Second
	// maxClaimRetry 是等别的成员交出分区时，多久看一次分区锁放了没有；续期的间隔更短时用续期的间隔。
	maxClaimRetry = time.Second
)

// 消费组的工作方式：
//
//   - 每次 Consume 是一个成员，在 mqueue_members 里一行，每隔 session_timeout 的三分之一续期一次，处理函数运行时照样续期；
//     过期（进程挂了）的成员由别的成员删除。
//   - 每个成员按同样的规则（assign）计算整个消费组的分配，只认领分给自己的分区，所以不需要选主。
//   - 分区由 mqueue_claims 里的锁保证同一时间只有一个成员处理：成员计算出新分配时，交出去的分区先停止处理再释放锁，
//     新分到的分区等锁释放或过期后才开始处理。锁随成员一起续期，提交位置时检查锁还是自己的，防止被判过期后还在提交。
//   - 过期时间（毫秒）用 clock：SQLite 上是本机时钟，其他数据库上是数据库的时钟，各机器的时钟有偏差也不影响。
//   - 不靠 UPDATE 影响的行数判断行在不在：MySQL 默认返回改变了的行数，同一毫秒里续期两次时第二次是 0，
//     这时再查一次。

// member 是消费组里的一个成员，即一次 Consume 调用。owned 和 lastRenew 只在 Consume 的 goroutine 里使用。
type member struct {
	c          *conn
	group      string
	id         string
	client     string
	topics     []string // 排好序
	reset      mqueue.OffsetReset
	session    time.Duration
	heartbeat  time.Duration // 续期、重新计算分配的间隔：session 的三分之一
	claimRetry time.Duration // 等分区锁时重试的间隔
	fn         mqueue.ClaimFunc

	owned     map[topicPartition]*partitionRun // 分到的分区，包括还在等锁的
	lastRenew time.Time                        // 最后一次续期成功的时间
	failed    chan error                       // 某个分区的 fn 返回的第一个错误
}

// partitionRun 是处理一个分区的 goroutine。
type partitionRun struct {
	cancel   context.CancelFunc
	done     chan struct{} // goroutine 结束（已经释放锁）时关闭
	acquired atomic.Bool   // 已经拿到锁
	stopping bool          // 已经取消（不再分给自己或锁被抢走），等它结束
}

// Consume 实现 mqueue.Conn：以消费组 opts.GroupID 的一个新成员加入，每隔 session_timeout 的三分之一续期、重新计算分配，
// 直到 ctx 结束或某个分区的 fn 出错。返回前停止所有分区、释放锁、退出消费组。订阅的 topic 不存在、
// 队列的表没建时返回错误；之后数据库暂时不通只记日志，下次续期再试。
func (c *conn) Consume(ctx context.Context, opts mqueue.ConsumeOptions, fn mqueue.ClaimFunc) error {
	if len(opts.Topics) == 0 {
		return errors.New("no topics to consume")
	}
	if opts.SessionTimeout <= 0 {
		return errors.New("session timeout must be positive")
	}
	if err := c.ready(ctx); err != nil {
		return err
	}
	if err := c.requireTopics(ctx, opts.Topics); err != nil {
		return err
	}
	heartbeat := max(opts.SessionTimeout/3, time.Millisecond)
	m := &member{
		c:          c,
		group:      opts.GroupID,
		id:         newMemberID(),
		client:     clientName(),
		topics:     slices.Sorted(slices.Values(opts.Topics)),
		reset:      opts.AutoOffsetReset,
		session:    opts.SessionTimeout,
		heartbeat:  heartbeat,
		claimRetry: min(heartbeat, maxClaimRetry),
		fn:         fn,
		owned:      make(map[topicPartition]*partitionRun),
		failed:     make(chan error, 1),
	}
	c.watch.start()
	defer c.watch.stop()
	for {
		err := m.join(ctx)
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			return nil // 还没加入就停止了
		}
		c.logger.LogAttrs(ctx, slog.LevelWarn, "join consumer group failed, retrying", mlog.Err(err))
		if !sleep(ctx, m.heartbeat) {
			return nil
		}
	}
	defer m.leave(ctx)

	ticker := time.NewTicker(m.heartbeat)
	defer ticker.Stop()
	for {
		m.sync(ctx)
		select {
		case <-ctx.Done():
			return nil
		case err := <-m.failed:
			return err
		case <-ticker.C:
		}
	}
}

// newMemberID 返回随机的成员 ID。
func newMemberID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b) // crypto/rand.Read 不会失败
	return hex.EncodeToString(b)
}

// clientName 返回主机名和进程号，记在成员表里，排查是哪个进程持有分区用。
func clientName() string {
	host, _ := os.Hostname()
	return host + ":" + strconv.Itoa(os.Getpid())
}

// join 插入成员行。订阅的 topic 用空格分隔：名字里没有空白。
func (m *member) join(ctx context.Context) error {
	if err := m.c.clock.sync(ctx, m.c.db); err != nil {
		return err
	}
	local := time.Now()
	err := m.c.db.WithContext(ctx).Exec(
		"INSERT INTO mqueue_members (group_id, member_id, client, topics, expires_at) VALUES (?, ?, ?, ?, ?)",
		m.group, m.id, m.client, strings.Join(m.topics, " "), m.c.clock.now().Add(m.session).UnixMilli(),
	).Error
	if err != nil {
		return err
	}
	m.lastRenew = local
	return nil
}

// leave 停止所有分区，等它们的 fn 返回、释放锁，再删除成员行。
func (m *member) leave(ctx context.Context) {
	for _, r := range m.owned {
		r.cancel()
	}
	for _, r := range m.owned {
		<-r.done
	}
	lctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	db := m.c.db.WithContext(lctx)
	err := errors.Join(
		db.Exec("DELETE FROM mqueue_claims WHERE group_id = ? AND member_id = ?", m.group, m.id).Error,
		db.Exec("DELETE FROM mqueue_members WHERE group_id = ? AND member_id = ?", m.group, m.id).Error,
	)
	if err != nil {
		m.c.logger.LogAttrs(lctx, slog.LevelWarn, "leave consumer group failed, other members take over after session timeout", mlog.Err(err))
	}
}

// sync 续期，再按最新的成员重新计算分配，停止交出去的分区、开始处理新分到的分区。
// 数据库出错时记日志，下次续期再试；连续 session_timeout 续期失败时停止所有分区，因为别的成员已经认为它挂了。
func (m *member) sync(ctx context.Context) {
	m.reap()
	if err := m.renew(ctx); err != nil {
		if ctx.Err() != nil {
			return
		}
		m.c.logger.LogAttrs(ctx, slog.LevelWarn, "consumer group heartbeat failed", mlog.Err(err))
		if time.Since(m.lastRenew) > m.session {
			for _, r := range m.owned {
				r.stopping = true
				r.cancel()
			}
		}
		return
	}
	target, err := m.assignment(ctx)
	if err != nil {
		if ctx.Err() == nil {
			m.c.logger.LogAttrs(ctx, slog.LevelWarn, "consumer group assignment failed", mlog.Err(err))
		}
		return
	}
	m.rebalance(ctx, target)
}

// reap 去掉已经结束的分区，下次分配到时重新开始。
func (m *member) reap() {
	for tp, r := range m.owned {
		select {
		case <-r.done:
			delete(m.owned, tp)
		default:
		}
	}
}

// renew 按需重新测量时钟，续期成员行和自己持有的锁，删除过期的成员。成员行被别人当成过期删掉时重新加入；
// 持有的锁被别人抢走（续期太晚）时停止这些分区。
func (m *member) renew(ctx context.Context) error {
	if err := m.c.clock.sync(ctx, m.c.db); err != nil {
		return err
	}
	held := make(map[topicPartition]bool) // 续期前已经拿到锁的分区
	for tp, r := range m.owned {
		if r.acquired.Load() && !r.stopping {
			held[tp] = true
		}
	}
	local, now := time.Now(), m.c.clock.now()
	expires := now.Add(m.session).UnixMilli()
	db := m.c.db.WithContext(ctx)
	res := db.Exec("UPDATE mqueue_members SET expires_at = ? WHERE group_id = ? AND member_id = ?", expires, m.group, m.id)
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		var n int64
		if err := db.Raw("SELECT COUNT(*) FROM mqueue_members WHERE group_id = ? AND member_id = ?", m.group, m.id).Scan(&n).Error; err != nil {
			return err
		}
		if n == 0 {
			m.c.logger.LogAttrs(ctx, slog.LevelWarn, "consumer group member expired, rejoining")
			if err := m.join(ctx); err != nil {
				return err
			}
		}
	}
	if err := db.Exec("DELETE FROM mqueue_members WHERE group_id = ? AND expires_at < ?", m.group, now.UnixMilli()).Error; err != nil {
		return err
	}
	if err := db.Exec("UPDATE mqueue_claims SET expires_at = ? WHERE group_id = ? AND member_id = ?", expires, m.group, m.id).Error; err != nil {
		return err
	}
	var still []topicPartition
	if err := db.Raw("SELECT topic, part FROM mqueue_claims WHERE group_id = ? AND member_id = ?", m.group, m.id).Scan(&still).Error; err != nil {
		return err
	}
	m.lastRenew = local
	for _, tp := range still {
		delete(held, tp)
	}
	for tp := range held { // 剩下的是被抢走的
		m.c.logger.LogAttrs(ctx, slog.LevelWarn, "partition lock lost", slog.String("topic", tp.Topic), slog.Int("partition", tp.Part))
		m.owned[tp].stopping = true
		m.owned[tp].cancel()
	}
	return nil
}

// assignment 读取消费组的成员和它们订阅的 topic 的分区数，返回分给自己的分区。
func (m *member) assignment(ctx context.Context) (map[topicPartition]bool, error) {
	var rows []struct {
		MemberID string
		Topics   string
	}
	if err := m.c.db.WithContext(ctx).Raw("SELECT member_id, topics FROM mqueue_members WHERE group_id = ?", m.group).Scan(&rows).Error; err != nil {
		return nil, err
	}
	members := make([]memberTopics, len(rows))
	all := make(map[string]bool)
	for i, r := range rows {
		members[i] = memberTopics{ID: r.MemberID, Topics: strings.Fields(r.Topics)}
		for _, t := range members[i].Topics {
			all[t] = true
		}
	}
	counts, err := m.c.partitionCounts(ctx, slices.Sorted(maps.Keys(all)))
	if err != nil {
		return nil, err
	}
	target := make(map[topicPartition]bool)
	for _, tp := range assign(members, counts)[m.id] {
		target[tp] = true
	}
	return target, nil
}

// rebalance 停止不再分给自己的分区，开始处理新分到的分区。
func (m *member) rebalance(ctx context.Context, target map[topicPartition]bool) {
	var added, revoked []string
	for tp, r := range m.owned {
		if !target[tp] && !r.stopping {
			r.stopping = true
			r.cancel()
			revoked = append(revoked, tp.String())
		}
	}
	for tp := range target {
		if _, ok := m.owned[tp]; ok {
			continue
		}
		pctx, cancel := context.WithCancel(ctx)
		r := &partitionRun{cancel: cancel, done: make(chan struct{})}
		m.owned[tp] = r
		go m.runPartition(pctx, tp, r)
		added = append(added, tp.String())
	}
	if len(added) > 0 || len(revoked) > 0 {
		slices.Sort(added)
		slices.Sort(revoked)
		m.c.logger.LogAttrs(ctx, slog.LevelInfo, "consumer group rebalanced", slog.String("group_id", m.group),
			slog.String("member", m.id), slog.Any("assigned", added), slog.Any("revoked", revoked))
	}
}

// runPartition 等拿到分区锁后处理这个分区，ctx 结束（分区交出去或停止消费）、fn 返回后才释放锁。
func (m *member) runPartition(ctx context.Context, tp topicPartition, r *partitionRun) {
	defer close(r.done)
	defer r.cancel()
	for {
		ok, err := m.tryClaim(ctx, tp)
		if err != nil && ctx.Err() == nil {
			m.c.logger.LogAttrs(ctx, slog.LevelWarn, "claim partition failed",
				slog.String("topic", tp.Topic), slog.Int("partition", tp.Part), mlog.Err(err))
		}
		if ok {
			break
		}
		if !sleep(ctx, m.claimRetry) {
			return
		}
	}
	r.acquired.Store(true)
	defer m.release(ctx, tp)

	cl, err := m.newClaim(ctx, tp)
	if err != nil {
		if ctx.Err() == nil {
			m.c.logger.LogAttrs(ctx, slog.LevelWarn, "read committed offset failed",
				slog.String("topic", tp.Topic), slog.Int("partition", tp.Part), mlog.Err(err))
		}
		return // 释放锁，下次续期重新分配
	}
	if err := m.fn(ctx, cl); err != nil {
		select {
		case m.failed <- err:
		default:
		}
	}
}

// tryClaim 尝试拿分区锁：先删掉过期的锁，没有锁时插入自己的，再看锁是不是自己的。锁本来就是自己的时
// 也算拿到，它随成员一起续期。不看 INSERT 影响的行数：MySQL 上它和连接参数 clientFoundRows 有关。
func (m *member) tryClaim(ctx context.Context, tp topicPartition) (bool, error) {
	now := m.c.clock.now()
	db := m.c.db.WithContext(ctx)
	err := db.Exec("DELETE FROM mqueue_claims WHERE group_id = ? AND topic = ? AND part = ? AND expires_at < ?",
		m.group, tp.Topic, tp.Part, now.UnixMilli()).Error
	if err != nil {
		return false, err
	}
	err = db.Exec(m.c.dialect.insertIgnore("mqueue_claims", "group_id, topic, part, member_id, expires_at", "group_id, topic, part", "(?, ?, ?, ?, ?)"),
		m.group, tp.Topic, tp.Part, m.id, now.Add(m.session).UnixMilli()).Error
	if err != nil {
		return false, err
	}
	return m.holds(db, tp, false)
}

// holds 返回分区锁是不是自己的。lock 为 true 时按 dialect.lockRead() 读最新的数据并锁住这一行，在事务里用。
func (m *member) holds(db *gorm.DB, tp topicPartition, lock bool) (bool, error) {
	var hint, suffix string
	if lock {
		hint, suffix = m.c.dialect.lockRead()
	}
	var owner []string
	err := db.Raw("SELECT member_id FROM mqueue_claims"+hint+" WHERE group_id = ? AND topic = ? AND part = ?"+suffix, m.group, tp.Topic, tp.Part).
		Scan(&owner).Error
	return len(owner) == 1 && owner[0] == m.id, err
}

// release 释放分区锁。这时 ctx 通常已经结束，换一个不会被取消的 ctx；失败时锁在 session_timeout 后过期。
func (m *member) release(ctx context.Context, tp topicPartition) {
	rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), releaseTimeout)
	defer cancel()
	err := m.c.db.WithContext(rctx).Exec("DELETE FROM mqueue_claims WHERE group_id = ? AND topic = ? AND part = ? AND member_id = ?",
		m.group, tp.Topic, tp.Part, m.id).Error
	if err != nil {
		m.c.logger.LogAttrs(rctx, slog.LevelWarn, "release partition lock failed",
			slog.String("topic", tp.Topic), slog.Int("partition", tp.Part), mlog.Err(err))
	}
}

// memberTopics 是一个成员和它订阅的 topic。
type memberTopics struct {
	ID     string
	Topics []string
}

// assign 计算整个消费组的分配，返回成员 ID → 分区。和 Kafka 的 RoundRobinAssignor 一样：
// 成员按 ID 排序，所有被订阅的分区按 topic、分区号排序，依次分给下一个订阅了这个 topic 的成员，
// 所以各成员分到的分区数最多差一个。所有成员用同样的输入算出同样的结果。
// partitions 是 topic → 分区数，没有的 topic 当作 0 个分区。
func assign(members []memberTopics, partitions map[string]int) map[string][]topicPartition {
	out := make(map[string][]topicPartition, len(members))
	if len(members) == 0 {
		return out
	}
	members = slices.SortedFunc(slices.Values(members), func(a, b memberTopics) int { return strings.Compare(a.ID, b.ID) })
	subscribed := make([]map[string]bool, len(members))
	all := make(map[string]bool)
	for i, mt := range members {
		subscribed[i] = make(map[string]bool, len(mt.Topics))
		for _, t := range mt.Topics {
			subscribed[i][t] = true
			all[t] = true
		}
	}
	k := 0 // 下一个候选成员
	for _, t := range slices.Sorted(maps.Keys(all)) {
		for p := range partitions[t] {
			for range members {
				i := k % len(members)
				k++
				if subscribed[i][t] {
					out[members[i].ID] = append(out[members[i].ID], topicPartition{Topic: t, Part: p})
					break
				}
			}
		}
	}
	return out
}

// sleep 等待 d，ctx 先结束时返回 false。
func sleep(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-t.C:
		return true
	}
}
