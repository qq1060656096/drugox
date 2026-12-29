package database

import (
	"context"
	"fmt"
	"log/slog"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
)

// claim 是成员拿到锁的一个分区，只在一个 goroutine 里使用。
type claim struct {
	m    *member
	tp   topicPartition
	next int64           // 下一条要读的 offset
	buf  []mqueue.Record // 读出来还没返回的记录，最多 fetchSize 条
	size int             // 下一批最多读多少条：读失败时减半，读到后加倍，最多 fetchSize，不让很大的一批一直超时
}

var _ mqueue.Claim = (*claim)(nil)

// newClaim 从提交的位置开始读分区；消费组没有提交过时，earliest 从 offset 0 开始（按 offset 往后找到的第一条
// 就是还保留着的最早一条），latest 从分区现在的末尾开始。
func (m *member) newClaim(ctx context.Context, tp topicPartition) (*claim, error) {
	db := m.c.db.WithContext(ctx)
	var committed []int64
	err := db.Raw("SELECT next_offset FROM mqueue_offsets WHERE group_id = ? AND topic = ? AND part = ?", m.group, tp.Topic, tp.Part).
		Scan(&committed).Error
	if err != nil {
		return nil, err
	}
	cl := &claim{m: m, tp: tp, size: fetchSize}
	switch {
	case len(committed) > 0:
		cl.next = committed[0]
	case m.reset == mqueue.OffsetLatest:
		if err := db.Raw("SELECT next_offset FROM mqueue_partitions WHERE topic = ? AND part = ?", tp.Topic, tp.Part).Scan(&cl.next).Error; err != nil {
			return nil, err
		}
	}
	return cl, nil
}

// Topic 实现 mqueue.Claim。
func (cl *claim) Topic() string { return cl.tp.Topic }

// Partition 实现 mqueue.Claim。
func (cl *claim) Partition() int { return cl.tp.Part }

// Next 实现 mqueue.Claim。缓存用完时从库里读一批；没有新记录时等到 watcher 发现分区有新写入，或 ctx 结束。
// 读库出错时记日志，过一会儿再试，不把临时的错误（如 SQLite 忙）当成消费失败。
func (cl *claim) Next(ctx context.Context) (mqueue.Record, error) {
	for {
		if err := ctx.Err(); err != nil {
			return mqueue.Record{}, err
		}
		if len(cl.buf) > 0 {
			r := cl.buf[0]
			cl.buf = cl.buf[1:]
			return r, nil
		}
		wait := cl.m.c.watch.wait() // 先取通道再读库，读完之后的写入一定能唤醒
		from, limit := cl.next, cl.size
		recs, err := boundedQuery(ctx, cl.m.timeout, func(ctx context.Context) ([]mqueue.Record, error) {
			return cl.m.c.readRecords(ctx, cl.tp, from, limit)
		})
		switch {
		case err != nil && ctx.Err() != nil:
			return mqueue.Record{}, ctx.Err()
		case err != nil:
			cl.m.c.logger.LogAttrs(ctx, slog.LevelWarn, "fetch records failed",
				slog.String("topic", cl.tp.Topic), slog.Int("partition", cl.tp.Part), mlog.Err(err))
			cl.size = max(limit/2, 1)
			if !sleep(ctx, cl.m.check) {
				return mqueue.Record{}, ctx.Err()
			}
		case len(recs) > 0:
			cl.buf = recs
			cl.next = recs[len(recs)-1].Offset + 1
			cl.size = min(limit*2, fetchSize)
		default:
			select {
			case <-ctx.Done():
				return mqueue.Record{}, ctx.Err()
			case <-wait:
			}
		}
	}
}

// Commit 实现 mqueue.Claim，最多等 member.timeout，见 commit。
func (cl *claim) Commit(ctx context.Context, next int64) error {
	return bounded(ctx, cl.m.timeout, func(ctx context.Context) error { return cl.commit(ctx, next) })
}

// commit 在一个事务里检查分区锁还是自己的（顺便续期），再记下下次从 next 开始读。
// 锁已经被别的成员拿走时不提交，返回错误。续期没有改到行时（MySQL 上过期时间没变也是 0 行）再读一次锁，
// 在 MySQL、PostgreSQL、Oracle 上锁住这一行，提交前别人改不了。
func (cl *claim) commit(ctx context.Context, next int64) error {
	m := cl.m
	now := m.c.clock.now()
	return m.c.transaction(ctx, func(tx *gorm.DB) error {
		res := tx.Exec("UPDATE mqueue_claims SET expires_at = ? WHERE group_id = ? AND topic = ? AND part = ? AND member_id = ?",
			now.Add(m.session).UnixMilli(), m.group, cl.tp.Topic, cl.tp.Part, m.id)
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected == 0 {
			held, err := m.holds(tx, cl.tp, true)
			if err != nil {
				return err
			}
			if !held {
				return fmt.Errorf("partition %s is no longer held by this member", cl.tp)
			}
		}
		return tx.Exec(m.c.upsertOffset(), m.group, cl.tp.Topic, cl.tp.Part, next, next).Error
	})
}
