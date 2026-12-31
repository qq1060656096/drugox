package database

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mqueue"
)

// Send 实现 mqueue.Conn。数据库连接上生产者没有自己的参数，producer 用不到：都是一个事务写入，提交后才返回。
func (c *conn) Send(ctx context.Context, _ string, records []mqueue.Record) error {
	return c.send(ctx, records)
}

// SendDeadLetter 实现 mqueue.Conn，写入的方式和 Send 一样。
func (c *conn) SendDeadLetter(ctx context.Context, records []mqueue.Record) error {
	return c.send(ctx, records)
}

// send 在一个事务里写入 records：先按后端里实际的分区数给每条记录定分区，再按分区给 next_offset 加上条数，
// 拿到一段连续的 offset 后插入记录。topic 不存在时一条都不写，返回包装 mqueue.ErrTopicNotFound 的错误。
// 写入成功后填好每条记录的 Partition、Offset、Time，唤醒本进程里等待新消息的分区。
// 改 next_offset 锁住了分区行，同一个分区的发送依次提交，offset 小的先提交，消费者按 offset 读不会跳过还没提交的记录。
func (c *conn) send(ctx context.Context, records []mqueue.Record) error {
	if len(records) == 0 {
		return nil
	}
	if c.writer != nil {
		select {
		case c.writer <- struct{}{}:
			defer func() { <-c.writer }()
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err := c.ready(ctx); err != nil {
		return err
	}
	var names []string
	for _, r := range records {
		if !slices.Contains(names, r.Topic) {
			names = append(names, r.Topic)
		}
	}
	counts, err := c.partitionCounts(ctx, names)
	if err != nil {
		return err
	}
	for _, name := range names {
		if counts[name] == 0 {
			return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name)
		}
	}
	if err := c.clock.sync(ctx, c.db); err != nil {
		return err
	}

	parts := make([]int, len(records))
	headers := make([][]byte, len(records))
	byPart := make(map[topicPartition][]int) // 分区 → records 的下标，保持原来的顺序
	for i, r := range records {
		n := counts[r.Topic]
		if r.Key != "" {
			parts[i] = mqueue.KeyPartition(r.Key, n)
		} else {
			parts[i] = int((c.next.Add(1) - 1) % uint64(n))
		}
		h, err := encodeHeaders(r.Headers)
		if err != nil {
			return err
		}
		headers[i] = h
		tp := topicPartition{Topic: r.Topic, Part: parts[i]}
		byPart[tp] = append(byPart[tp], i)
	}
	order := make([]topicPartition, 0, len(byPart))
	for tp := range byPart {
		order = append(order, tp)
	}
	slices.SortFunc(order, compareTP) // 按固定顺序锁分区行，避免 MySQL、PostgreSQL 上两个发送互相等待

	offsets := make([]int64, len(records))
	ts := c.clock.now().UnixNano()
	err = c.transaction(ctx, func(tx *gorm.DB) error {
		for _, tp := range order {
			idx := byPart[tp]
			// 先写：SQLite 的事务一开始就拿写锁，不会在读之后升级锁失败
			res := tx.Exec("UPDATE mqueue_partitions SET next_offset = next_offset + ? WHERE topic = ? AND part = ?", len(idx), tp.Topic, tp.Part)
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected == 0 { // 查过分区数之后 topic 被删了
				return fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, tp.Topic)
			}
			var next int64
			if err := tx.Raw("SELECT next_offset FROM mqueue_partitions WHERE topic = ? AND part = ?", tp.Topic, tp.Part).Scan(&next).Error; err != nil {
				return err
			}
			first := next - int64(len(idx))
			for j, i := range idx {
				offsets[i] = first + int64(j)
			}
		}
		for start := 0; start < len(records); {
			end := insertEnd(records, headers, start)
			if err := insertRecords(tx, c.dialect, records, parts, offsets, headers, ts, start, end); err != nil {
				return err
			}
			start = end
		}
		return nil
	})
	if err != nil {
		return err
	}
	at := time.Unix(0, ts)
	for i := range records {
		records[i].Partition = parts[i]
		records[i].Offset = offsets[i]
		records[i].Time = at
	}
	c.watch.notify()
	return nil
}

// insertEnd 返回从 start 开始的一条 INSERT 写到哪里（不含）：最多 insertBatch 条，key、内容和 header
// 加起来不超过 insertBytes，至少一条。
func insertEnd(records []mqueue.Record, headers [][]byte, start int) int {
	end, size := start, 0
	for end < len(records) && end-start < insertBatch {
		size += len(records[end].Key) + len(records[end].Value) + len(headers[end])
		if end > start && size > insertBytes {
			break
		}
		end++
	}
	return end
}

// insertRecords 用一条 INSERT 写入 records[start:end]，parts、offsets、headers 和 records 按下标对应，ts 是写入时间（Unix 纳秒）。
func insertRecords(tx *gorm.DB, d dialect, records []mqueue.Record, parts []int, offsets []int64, headers [][]byte, ts int64, start, end int) error {
	var sb strings.Builder
	args := make([]any, 0, (end-start)*7)
	for i := start; i < end; i++ {
		if i > start {
			sb.WriteString(", ")
		}
		sb.WriteString("(?, ?, ?, ?, ?, ?, ?)")
		r := records[i]
		key := []byte(r.Key) // Go 将空字符串转成非 nil 的空切片，不会传入 NULL
		args = append(args, r.Topic, parts[i], offsets[i], key, r.Value, headers[i], ts)
	}
	// 语句里带着消息的 key、内容和 header，可能是用户的隐私，不记 SQL 日志；失败时错误照样返回
	tx = tx.Session(&gorm.Session{Logger: logger.Discard})
	return tx.Exec(d.insert("mqueue_records", "topic, part, msg_offset, msg_key, msg_value, headers, ts", sb.String()), args...).Error
}
