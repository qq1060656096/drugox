package database

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mlog"
	"github.com/qq1060656096/drugox/mqueue"
)

// claim 是成员拿到锁的一个分区，只在一个 goroutine 里使用。
type claim struct {
	m    *member
	tp   topicPartition
	next int64           // 下一条要读的序号
	buf  []mqueue.Record // 读出来还没返回的记录
}

var _ mqueue.Claim = (*claim)(nil)

// newClaim 从提交的位置开始读分区；消费组没有提交过时，earliest 从序号 0（还保留着的最早一条）开始，
// latest 从分区现在的末尾开始。
func (m *member) newClaim(ctx context.Context, tp topicPartition) (*claim, error) {
	db := m.c.db.WithContext(ctx)
	var committed []int64
	err := db.Raw("SELECT next_seq FROM mqueue_offsets WHERE group_id = ? AND topic = ? AND part = ?", m.group, tp.Topic, tp.Part).
		Scan(&committed).Error
	if err != nil {
		return nil, err
	}
	cl := &claim{m: m, tp: tp}
	switch {
	case len(committed) > 0:
		cl.next = committed[0]
	case m.start == mqueue.StartLatest:
		if err := db.Raw("SELECT next_seq FROM mqueue_partitions WHERE topic = ? AND part = ?", tp.Topic, tp.Part).Scan(&cl.next).Error; err != nil {
			return nil, err
		}
	}
	return cl, nil
}

func (cl *claim) Topic() string  { return cl.tp.Topic }
func (cl *claim) Partition() int { return cl.tp.Part }

// Next 返回下一条记录。缓存用完时从库里读一批；没有新记录时等到 watcher 发现分区有新写入，或 ctx 结束。
// 读库出错时记日志，过一个心跳间隔再试，不把临时的错误（如 SQLite 忙）当成消费失败。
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
		recs, err := cl.fetch(ctx)
		switch {
		case err != nil && ctx.Err() != nil:
			return mqueue.Record{}, ctx.Err()
		case err != nil:
			cl.m.c.logger.LogAttrs(ctx, slog.LevelWarn, "fetch records failed",
				slog.String("topic", cl.tp.Topic), slog.Int("partition", cl.tp.Part), mlog.Err(err))
			if !sleep(ctx, cl.m.heartbeat) {
				return mqueue.Record{}, ctx.Err()
			}
		case len(recs) > 0:
			cl.buf = recs
		default:
			select {
			case <-ctx.Done():
				return mqueue.Record{}, ctx.Err()
			case <-wait:
			}
		}
	}
}

// recordRow 是 mqueue_records 的一行。
type recordRow struct {
	Seq      int64
	MsgKey   []byte
	MsgValue []byte
	Headers  []byte
	Ts       int64
}

// fetch 从 next 开始按序号读一批记录，读到的话把 next 移到最后一条之后。
func (cl *claim) fetch(ctx context.Context) ([]mqueue.Record, error) {
	var rows []recordRow
	err := cl.m.c.db.WithContext(ctx).Raw(
		"SELECT seq, msg_key, msg_value, headers, ts FROM mqueue_records WHERE topic = ? AND part = ? AND seq >= ? ORDER BY seq"+cl.m.c.dialect.limit(),
		cl.tp.Topic, cl.tp.Part, cl.next, fetchSize,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	recs := make([]mqueue.Record, len(rows))
	for i, row := range rows {
		hs, err := decodeHeaders(row.Headers)
		if err != nil {
			return nil, fmt.Errorf("record %s/%d: %w", cl.tp, row.Seq, err)
		}
		recs[i] = mqueue.Record{
			Topic:     cl.tp.Topic,
			Partition: cl.tp.Part,
			Position:  formatPosition(row.Seq),
			Key:       string(row.MsgKey),
			Value:     row.MsgValue,
			Headers:   hs,
			Time:      time.Unix(0, row.Ts),
		}
	}
	if len(rows) > 0 {
		cl.next = rows[len(rows)-1].Seq + 1
	}
	return recs, nil
}

// Commit 在一个事务里检查分区锁还是自己的（顺便续期），再记下下次从 position 之后开始读。
// 锁已经被别的成员拿走时不提交，返回错误。续期没有改到行时（MySQL 上过期时间没变也是 0 行）再读一次锁，
// 在 MySQL、PostgreSQL 上锁住这一行，提交前别人改不了。
func (cl *claim) Commit(ctx context.Context, position string) error {
	seq, err := strconv.ParseInt(position, 10, 64)
	if err != nil {
		return fmt.Errorf("invalid position %q", position)
	}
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
		return tx.Exec(m.c.dialect.upsert("mqueue_offsets", "group_id, topic, part, next_seq, updated_at",
			"group_id, topic, part", "(?, ?, ?, ?, ?)", "next_seq = ?, updated_at = ?"),
			m.group, cl.tp.Topic, cl.tp.Part, seq+1, now.UnixMilli(), seq+1, now.UnixMilli()).Error
	})
}
