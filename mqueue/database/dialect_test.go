package database

import (
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mqueue"
)

func TestDialectSQL(t *testing.T) {
	const cols, keys = "topic, part, next_seq", "topic, part"
	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, 0) ON CONFLICT (topic, part) DO NOTHING",
		sqlite.insertIgnore("p", cols, keys, "(?, ?, 0)"))
	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, 0) ON CONFLICT (topic, part) DO NOTHING",
		postgres.insertIgnore("p", cols, keys, "(?, ?, 0)"))
	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, 0) ON DUPLICATE KEY UPDATE topic = topic",
		mysql.insertIgnore("p", cols, keys, "(?, ?, 0)"))
	assert.Equal(t, "MERGE INTO p WITH (HOLDLOCK, FORCESEEK) AS t USING (VALUES (?, ?, 0), (?, ?, 0)) AS s (topic, part, next_seq) "+
		"ON t.topic = s.topic AND t.part = s.part "+
		"WHEN NOT MATCHED THEN INSERT (topic, part, next_seq) VALUES (s.topic, s.part, s.next_seq);",
		sqlserver.insertIgnore("p", cols, keys, "(?, ?, 0), (?, ?, 0)"))
	assert.Equal(t, "BEGIN FOR i IN 1 .. 2 LOOP BEGIN "+
		"MERGE INTO p t USING (SELECT ? topic, ? part, 0 next_seq FROM DUAL UNION ALL SELECT ? topic, ? part, 0 next_seq FROM DUAL) s "+
		"ON (t.topic = s.topic AND t.part = s.part) "+
		"WHEN NOT MATCHED THEN INSERT (topic, part, next_seq) VALUES (s.topic, s.part, s.next_seq); EXIT; "+
		"EXCEPTION WHEN DUP_VAL_ON_INDEX THEN IF i = 2 THEN RAISE; END IF; END; END LOOP; END;",
		oracle.insertIgnore("p", cols, keys, "(?, ?, 0), (?, ?, 0)"))

	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, ?) ON CONFLICT (topic, part) DO UPDATE SET next_seq = ?",
		sqlite.upsert("p", cols, keys, "(?, ?, ?)", "next_seq = ?"))
	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, ?) ON CONFLICT (topic, part) DO UPDATE SET next_seq = ?",
		postgres.upsert("p", cols, keys, "(?, ?, ?)", "next_seq = ?"))
	assert.Equal(t, "INSERT INTO p (topic, part, next_seq) VALUES (?, ?, ?) ON DUPLICATE KEY UPDATE next_seq = ?",
		mysql.upsert("p", cols, keys, "(?, ?, ?)", "next_seq = ?"))
	assert.Equal(t, "MERGE INTO p WITH (HOLDLOCK, FORCESEEK) AS t USING (VALUES (?, ?, ?)) AS s (topic, part, next_seq) "+
		"ON t.topic = s.topic AND t.part = s.part WHEN MATCHED THEN UPDATE SET next_seq = ? "+
		"WHEN NOT MATCHED THEN INSERT (topic, part, next_seq) VALUES (s.topic, s.part, s.next_seq);",
		sqlserver.upsert("p", cols, keys, "(?, ?, ?)", "next_seq = ?"))
	assert.Equal(t, "BEGIN FOR i IN 1 .. 2 LOOP BEGIN "+
		"MERGE INTO p t USING (SELECT ? topic, ? part, ? next_seq FROM DUAL) s ON (t.topic = s.topic AND t.part = s.part) "+
		"WHEN MATCHED THEN UPDATE SET next_seq = ? "+
		"WHEN NOT MATCHED THEN INSERT (topic, part, next_seq) VALUES (s.topic, s.part, s.next_seq); EXIT; "+
		"EXCEPTION WHEN DUP_VAL_ON_INDEX THEN IF i = 2 THEN RAISE; END IF; END; END LOOP; END;",
		oracle.upsert("p", cols, keys, "(?, ?, ?)", "next_seq = ?"))

	assert.Equal(t, "INSERT INTO p (topic, part) VALUES (?, ?), (?, 1)", sqlite.insert("p", "topic, part", "(?, ?), (?, 1)"))
	assert.Equal(t, "INSERT INTO p (topic, part) VALUES (?, ?), (?, 1)", sqlserver.insert("p", "topic, part", "(?, ?), (?, 1)"))
	assert.Equal(t, "INSERT ALL INTO p (topic, part) VALUES (?, ?) INTO p (topic, part) VALUES (?, 1) SELECT 1 FROM DUAL",
		oracle.insert("p", "topic, part", "(?, ?), (?, 1)"))

	lockRead := func(d dialect) []string { hint, suffix := d.lockRead(); return []string{hint, suffix} }
	assert.Equal(t, []string{"", ""}, lockRead(sqlite))
	assert.Equal(t, []string{"", " FOR UPDATE"}, lockRead(mysql))
	assert.Equal(t, []string{"", " FOR UPDATE"}, lockRead(postgres))
	assert.Equal(t, []string{" WITH (UPDLOCK, ROWLOCK)", ""}, lockRead(sqlserver))
	assert.Equal(t, []string{"", " FOR UPDATE"}, lockRead(oracle))
	assert.Equal(t, " LIMIT ?", sqlite.limit())
	assert.Equal(t, " LIMIT ?", mysql.limit())
	assert.Equal(t, " LIMIT ?", postgres.limit())
	assert.Equal(t, " OFFSET 0 ROWS FETCH NEXT ? ROWS ONLY", sqlserver.limit())
	assert.Equal(t, " OFFSET 0 ROWS FETCH NEXT ? ROWS ONLY", oracle.limit())
	assert.Empty(t, sqlite.timeSQL(), "sqlite uses the local clock")
	assert.NotEmpty(t, postgres.timeSQL(), "postgres uses the database clock")
	assert.NotEmpty(t, sqlserver.timeSQL(), "sqlserver uses the database clock")
	assert.NotEmpty(t, oracle.timeSQL(), "oracle uses the database clock")
	assert.Nil(t, sqlite.txOptions())
	assert.Nil(t, mysql.txOptions())
	assert.Equal(t, []*sql.TxOptions{{Isolation: sql.LevelReadCommitted}}, postgres.txOptions())
	assert.Nil(t, sqlserver.txOptions())
	assert.Nil(t, oracle.txOptions())
}

func TestClock(t *testing.T) {
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	assert.WithinDuration(t, time.Now(), c.clock.now(), time.Second, "sqlite uses the local clock")

	// 假装数据库的时钟比本机快一小时
	c.clock.query = "SELECT CAST((julianday('now') - 2440587.5) * 86400000000 AS INTEGER) + 3600000000"
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.InDelta(t, time.Hour, time.Until(c.clock.now()), float64(100*time.Millisecond), "follows the database clock")

	c.clock.query = "SELECT nope"
	require.NoError(t, c.clock.sync(t.Context(), c.db), "not measured again within the sync interval")
	c.clock.synced = time.Now().Add(-clockSyncInterval)
	assert.ErrorContains(t, c.clock.sync(t.Context(), c.db), "read database time: ")
	assert.InDelta(t, time.Hour, time.Until(c.clock.now()), float64(100*time.Millisecond), "keeps the last offset on errors")
}

func TestInsertEnd(t *testing.T) {
	const kib = 1 << 10
	cases := []struct {
		name  string
		sizes []int // 每条记录内容的字节数
		start int
		want  int
	}{
		{"all fit", []int{1, 2, 3}, 0, 3},
		{"from start", []int{1, 2, 3}, 1, 3},
		{"count limit", make([]int, insertBatch+5), 0, insertBatch},
		{"count limit from start", make([]int, insertBatch+5), 5, insertBatch + 5},
		{"byte limit", []int{600 * kib, 600 * kib, 1}, 0, 1},
		{"exactly the byte limit", []int{512 * kib, 512 * kib, 1}, 0, 2},
		{"one large record", []int{2 << 20, 1}, 0, 1},
		{"large record after small", []int{1, 2 << 20}, 0, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			recs := make([]mqueue.Record, len(c.sizes))
			for i, n := range c.sizes {
				recs[i].Value = make([]byte, n)
			}
			assert.Equal(t, c.want, insertEnd(recs, make([][]byte, len(recs)), c.start))
		})
	}
}
