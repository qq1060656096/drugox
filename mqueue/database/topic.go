package database

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/qq1060656096/drugox/mqueue"
)

// Topics 实现 mqueue.Conn：按 mqueue_partitions 里的行数返回各 topic 的分区数，没有行的 topic 不存在。
// 保留时间不存在库里，直接按配置执行，所以 Retention 是 mqueue.RetentionByConfig。
func (c *conn) Topics(ctx context.Context, names []string) ([]mqueue.TopicStatus, error) {
	if err := c.ready(ctx); err != nil {
		return nil, err
	}
	counts, err := c.partitionCounts(ctx, names)
	if err != nil {
		return nil, err
	}
	out := make([]mqueue.TopicStatus, len(names))
	for i, name := range names {
		out[i] = mqueue.TopicStatus{Name: name}
		if n := counts[name]; n > 0 {
			out[i] = mqueue.TopicStatus{Name: name, Exists: true, Partitions: n, Retention: mqueue.RetentionByConfig}
		}
	}
	return out, nil
}

// partitionCounts 返回 names 里每个 topic 的分区数，不存在的 topic 不在结果里。
func (c *conn) partitionCounts(ctx context.Context, names []string) (map[string]int, error) {
	counts := make(map[string]int, len(names))
	if len(names) == 0 {
		return counts, nil
	}
	var rows []struct {
		Topic string
		N     int
	}
	err := c.db.WithContext(ctx).
		Raw("SELECT topic, COUNT(*) AS n FROM mqueue_partitions WHERE topic IN ? GROUP BY topic", names).
		Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	for _, r := range rows {
		counts[r.Topic] = r.N
	}
	return counts, nil
}

// requireTopics 检查 names 里的 topic 都存在，缺的返回包装 mqueue.ErrTopicNotFound 的错误。
func (c *conn) requireTopics(ctx context.Context, names []string) error {
	counts, err := c.partitionCounts(ctx, names)
	if err != nil {
		return err
	}
	var errs []error
	for _, name := range names {
		if counts[name] == 0 {
			errs = append(errs, fmt.Errorf("%w: %s", mqueue.ErrTopicNotFound, name))
		}
	}
	return errors.Join(errs...)
}

// CreateTopic 实现 mqueue.Conn：给 spec 的每个分区插入一行，执行的就是 CreateTopicSQL 返回的 SQL。
// topic 已经有分区行时什么都不做，返回 false，哪怕分区数不一样。
func (c *conn) CreateTopic(ctx context.Context, spec mqueue.TopicSpec) (bool, error) {
	if err := c.ready(ctx); err != nil {
		return false, err
	}
	stmts, err := c.CreateTopicSQL(spec)
	if err != nil {
		return false, err
	}
	res := c.db.WithContext(ctx).Exec(stmts[0])
	if res.Error != nil {
		// 和别的进程同时建时后提交的那个报主键冲突，这时 topic 已经由对方建好了
		if counts, err := c.partitionCounts(ctx, []string{spec.Name}); err == nil && counts[spec.Name] > 0 {
			return false, nil
		}
		return false, res.Error
	}
	return res.RowsAffected > 0, nil
}

// CreateTopicSQL 实现 mqueue.SQLPrinter：返回一条 INSERT ... SELECT ... WHERE NOT EXISTS，不带结尾的分号。
func (c *conn) CreateTopicSQL(spec mqueue.TopicSpec) ([]string, error) {
	if err := validateName(spec.Name, MaxTopicNameLen); err != nil {
		return nil, err
	}
	if spec.Partitions < 1 {
		return nil, fmt.Errorf("topic %s: partitions must be at least 1", spec.Name)
	}
	return []string{c.dialect.createTopicSQL(spec)}, nil
}

// InitOffsets 实现 mqueue.Conn：执行的就是 InitOffsetsSQL 返回的 SQL，插入的行数就是这次定下位置的分区数。
// 和别的进程同时执行时后提交的那个报主键冲突，这时再执行一次，对方定下的分区已经不在范围里。
func (c *conn) InitOffsets(ctx context.Context, group string, topics []string, reset mqueue.OffsetReset) (int, error) {
	if err := c.ready(ctx); err != nil {
		return 0, err
	}
	stmts, err := c.InitOffsetsSQL(group, topics, reset)
	if err != nil || len(stmts) == 0 {
		return 0, err
	}
	if err := c.requireTopics(ctx, topics); err != nil {
		return 0, err
	}
	res := c.db.WithContext(ctx).Exec(stmts[0])
	if res.Error != nil && ctx.Err() == nil {
		res = c.db.WithContext(ctx).Exec(stmts[0])
	}
	return int(res.RowsAffected), res.Error
}

// InitOffsetsSQL 实现 mqueue.SQLPrinter：返回一条 INSERT ... SELECT ... WHERE NOT EXISTS，不带结尾的分号。
// 起始位置写成子查询，在执行的那一刻才算。
func (c *conn) InitOffsetsSQL(group string, topics []string, reset mqueue.OffsetReset) ([]string, error) {
	if err := validateName(group, MaxGroupIDLen); err != nil {
		return nil, err
	}
	for _, t := range topics {
		if err := validateName(t, MaxTopicNameLen); err != nil {
			return nil, err
		}
	}
	if reset != mqueue.OffsetEarliest && reset != mqueue.OffsetLatest {
		return nil, fmt.Errorf("invalid offset reset %q", reset)
	}
	if len(topics) == 0 {
		return nil, nil
	}
	return []string{c.dialect.initOffsetsSQL(group, topics, reset)}, nil
}

// partitionRow 是 mqueue_partitions、mqueue_offsets 里一个分区的位置。
type partitionRow struct {
	Topic      string
	Part       int
	NextOffset int64
}

// Lag 实现 mqueue.Conn：积压是分区的 next_offset 减去提交的位置；没有提交过、或者提交的位置之后的记录已经按保留时间
// 删掉一部分时，从分区里还保留着的最早一条算起。
func (c *conn) Lag(ctx context.Context, group string, topics []string) ([]mqueue.PartitionLag, error) {
	if err := c.ready(ctx); err != nil {
		return nil, err
	}
	if len(topics) == 0 {
		return nil, nil
	}
	if err := c.requireTopics(ctx, topics); err != nil {
		return nil, err
	}
	db := c.db.WithContext(ctx)
	var parts []partitionRow
	err := db.Raw("SELECT topic, part, next_offset FROM mqueue_partitions WHERE topic IN ? ORDER BY topic, part", topics).Scan(&parts).Error
	if err != nil {
		return nil, err
	}
	var offsets []partitionRow
	err = db.Raw("SELECT topic, part, next_offset FROM mqueue_offsets WHERE group_id = ? AND topic IN ?", group, topics).Scan(&offsets).Error
	if err != nil {
		return nil, err
	}
	committed := make(map[topicPartition]int64, len(offsets))
	for _, o := range offsets {
		committed[topicPartition{Topic: o.Topic, Part: o.Part}] = o.NextOffset
	}
	out := make([]mqueue.PartitionLag, len(parts))
	for i, p := range parts {
		tp := topicPartition{Topic: p.Topic, Part: p.Part}
		low, err := c.lowOffset(ctx, tp, p.NextOffset)
		if err != nil {
			return nil, err
		}
		l := mqueue.PartitionLag{Topic: p.Topic, Partition: p.Part, Committed: -1}
		from := low
		if next, ok := committed[tp]; ok {
			l.Committed = next
			from = max(from, next)
		}
		l.Lag = max(p.NextOffset-from, 0)
		out[i] = l
	}
	return out, nil
}

// lowOffset 返回分区里还保留着的最早一条的 offset，分区是空的时返回 empty。
func (c *conn) lowOffset(ctx context.Context, tp topicPartition, empty int64) (int64, error) {
	var low *int64
	err := c.db.WithContext(ctx).
		Raw("SELECT MIN(msg_offset) FROM mqueue_records WHERE topic = ? AND part = ?", tp.Topic, tp.Part).
		Scan(&low).Error
	if err != nil {
		return 0, err
	}
	if low == nil {
		return empty, nil
	}
	return *low, nil
}

// recordRow 是 mqueue_records 的一行。
type recordRow struct {
	MsgOffset int64
	MsgKey    []byte
	MsgValue  []byte
	Headers   []byte
	Ts        int64
}

// readRecords 按 offset 的顺序读分区 tp 里从 from（含）开始的最多 limit 条记录。
func (c *conn) readRecords(ctx context.Context, tp topicPartition, from int64, limit int) ([]mqueue.Record, error) {
	var rows []recordRow
	err := c.db.WithContext(ctx).Raw(
		"SELECT msg_offset, msg_key, msg_value, headers, ts FROM mqueue_records WHERE topic = ? AND part = ? AND msg_offset >= ? ORDER BY msg_offset"+c.dialect.limit(),
		tp.Topic, tp.Part, from, limit,
	).Scan(&rows).Error
	if err != nil {
		return nil, err
	}
	recs := make([]mqueue.Record, len(rows))
	for i, row := range rows {
		hs, err := decodeHeaders(row.Headers)
		if err != nil {
			return nil, fmt.Errorf("record %s/%d: %w", tp, row.MsgOffset, err)
		}
		recs[i] = mqueue.Record{
			Topic:     tp.Topic,
			Partition: tp.Part,
			Offset:    row.MsgOffset,
			Key:       string(row.MsgKey),
			Value:     row.MsgValue,
			Headers:   hs,
			Time:      time.Unix(0, row.Ts),
		}
	}
	return recs, nil
}

// hasPartition 返回分区 tp 在不在。
func (c *conn) hasPartition(ctx context.Context, tp topicPartition) (bool, error) {
	var n int64
	err := c.db.WithContext(ctx).Raw("SELECT COUNT(*) FROM mqueue_partitions WHERE topic = ? AND part = ?", tp.Topic, tp.Part).Scan(&n).Error
	return n > 0, err
}

// Read 实现 mqueue.Conn。from 之前的记录已经删掉时，按 offset 往后找到的第一条就是还保留着的最早一条。
func (c *conn) Read(ctx context.Context, topic string, partition int, from int64, limit int) ([]mqueue.Record, error) {
	if err := c.ready(ctx); err != nil {
		return nil, err
	}
	tp := topicPartition{Topic: topic, Part: partition}
	recs, err := c.readRecords(ctx, tp, from, limit)
	if err != nil || len(recs) > 0 {
		return recs, err
	}
	// 一条都没读到时才查分区在不在：读到了就一定在
	ok, err := c.hasPartition(ctx, tp)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	return nil, nil
}

// CommitOffset 实现 mqueue.Conn：记下消费组下次从 next 开始读，不检查分区锁，这个消费组没有成员在运行。
func (c *conn) CommitOffset(ctx context.Context, group, topic string, partition int, next int64) error {
	if err := c.ready(ctx); err != nil {
		return err
	}
	if next < 0 {
		return fmt.Errorf("invalid offset %d", next)
	}
	tp := topicPartition{Topic: topic, Part: partition}
	ok, err := c.hasPartition(ctx, tp)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("topic %s has no partition %d", topic, partition)
	}
	return c.db.WithContext(ctx).Exec(c.upsertOffset(), group, topic, partition, next, next).Error
}

// upsertOffset 返回写入或更新提交位置的语句，参数是 group_id、topic、part、next_offset、next_offset。
func (c *conn) upsertOffset() string {
	return c.dialect.upsert("mqueue_offsets", "group_id, topic, part, next_offset", "group_id, topic, part", "(?, ?, ?, ?)", "next_offset = ?")
}
