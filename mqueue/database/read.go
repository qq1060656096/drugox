package database

import (
	"context"
	"fmt"
	"strconv"
	"time"

	"github.com/qq1060656096/drugox/mqueue"
)

// Read 按序号读分区里从 from（含）开始的最多 limit 条记录。from 为空时从序号 0 开始，即还保留着的最早一条。
func (c *conn) Read(ctx context.Context, topic string, partition int, from string, limit int) ([]mqueue.Record, error) {
	var seq int64
	if from != "" {
		s, err := parsePosition(from)
		if err != nil {
			return nil, err
		}
		seq = s
	}
	var rows []recordRow
	err := c.db.WithContext(ctx).Raw(
		"SELECT seq, msg_key, msg_value, headers, ts FROM mqueue_records WHERE topic = ? AND part = ? AND seq >= ? ORDER BY seq"+c.dialect.limit(),
		topic, partition, seq, limit,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	tp := topicPartition{Topic: topic, Part: partition}
	recs := make([]mqueue.Record, len(rows))
	for i, row := range rows {
		hs, err := decodeHeaders(row.Headers)
		if err != nil {
			return nil, fmt.Errorf("record %s/%d: %w", tp, row.Seq, err)
		}
		recs[i] = mqueue.Record{
			Topic:     topic,
			Partition: partition,
			Position:  formatPosition(row.Seq),
			Key:       string(row.MsgKey),
			Value:     row.MsgValue,
			Headers:   hs,
			Time:      time.Unix(0, row.Ts),
		}
	}
	return recs, nil
}

// CommitOffset 记下消费组下次从 position 之后开始读，不检查分区锁：这个消费组没有成员在运行。
func (c *conn) CommitOffset(ctx context.Context, group, topic string, partition int, position string) error {
	seq, err := parsePosition(position)
	if err != nil {
		return err
	}
	now := c.clock.now().UnixMilli()
	return c.db.WithContext(ctx).Exec(c.dialect.upsert("mqueue_offsets", "group_id, topic, part, next_seq, updated_at",
		"group_id, topic, part", "(?, ?, ?, ?, ?)", "next_seq = ?, updated_at = ?"),
		group, topic, partition, seq+1, now, seq+1, now).Error
}

// parsePosition 把位置解析成序号，见 formatPosition。
func parsePosition(position string) (int64, error) {
	seq, err := strconv.ParseInt(position, 10, 64)
	if err != nil || seq < 0 {
		return 0, fmt.Errorf("invalid position %q", position)
	}
	return seq, nil
}
