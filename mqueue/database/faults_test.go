package database

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mqueue"
)

var errSQLFault = errors.New("database unavailable")

// interceptSQL 在本用例独立的数据库连接上拦截原生查询或写操作。
func interceptSQL(t *testing.T, db *gorm.DB, fn func(string, *gorm.DB)) {
	t.Helper()
	hook := func(tx *gorm.DB) { fn(tx.Statement.SQL.String(), tx) }
	require.NoError(t, db.Callback().Raw().Before("gorm:raw").Register("test:fault", hook))
	require.NoError(t, db.Callback().Row().Before("gorm:row").Register("test:fault", hook))
}

func TestDriverOptionErrors(t *testing.T) {
	for _, tc := range []struct {
		key   string
		value any
		want  string
	}{{"conn", "", "conn must not be empty"}, {"heartbeat_interval", "0s", "heartbeat_interval must be positive"}, {"cleanup_interval", "0s", "cleanup_interval must be positive"}} {
		opts := testOptions()
		opts[tc.key] = tc.value
		_, err := open(mqueue.DriverConfig{Options: opts})
		require.EqualError(t, err, tc.want)
	}
	require.IsType(t, quietCancel{}, quietCancel{logger.Discard}.LogMode(logger.Info))
}

func TestRecordStorageFailures(t *testing.T) {
	ctx := t.Context()
	c := newConn(t, testDBs[0], map[string]int{"orders": 1, "other": 1}, 0)
	tp := topicPartition{"orders", 0}
	specs := []mqueue.TopicSpec{{Name: "new_topic", Partitions: 1}}
	topics := []string{"orders"}
	msg := []mqueue.Record{{Topic: "orders", Value: []byte("first")}, {Topic: "other", Value: []byte("second")}}
	require.NoError(t, c.Publish(ctx, nil))
	require.ErrorIs(t, c.publishBatch(ctx, msg, func([]mqueue.Header) ([]byte, error) { return nil, errSQLFault }), errSQLFault)
	prefix := ""
	interceptSQL(t, c.db, func(q string, tx *gorm.DB) {
		if prefix != "" && strings.HasPrefix(q, prefix) {
			tx.AddError(errSQLFault)
		}
	})
	for _, prefix = range []string{"UPDATE mqueue_partitions SET next_seq", "SELECT next_seq FROM mqueue_partitions", "INSERT INTO mqueue_records"} {
		require.ErrorIs(t, c.Publish(ctx, msg), errSQLFault)
	}
	prefix = ""
	require.NoError(t, c.Publish(ctx, msg))
	require.Equal(t, "0", msg[0].Position, "failed transactions must not consume a sequence")
	records, err := c.Read(ctx, "orders", 0, "", 2)
	require.NoError(t, err)
	require.Len(t, records, 1)
	require.False(t, records[0].Time.IsZero())
	_, err = c.Topics(ctx, nil)
	require.NoError(t, err)
	prefix = "SELECT topic, COUNT(*)"
	_, err = c.Topics(ctx, topics)
	require.ErrorIs(t, err, errSQLFault)
	require.ErrorIs(t, c.CreateTopics(ctx, specs), errSQLFault)
	prefix = "INSERT INTO mqueue_partitions"
	require.ErrorIs(t, c.CreateTopics(ctx, specs), errSQLFault)
	for _, prefix = range []string{"SELECT topic, part, next_seq FROM mqueue_partitions", "SELECT topic, part, next_seq FROM mqueue_offsets", "SELECT MIN(seq)"} {
		_, err = c.Lag(ctx, "group", topics)
		require.ErrorIs(t, err, errSQLFault)
	}
	prefix = "SELECT seq, msg_key"
	_, err = c.Read(ctx, "orders", 0, "", 2)
	require.ErrorIs(t, err, errSQLFault)
	_, err = c.Read(ctx, "orders", 0, "-1", 2)
	require.ErrorContains(t, err, "invalid position")
	require.ErrorContains(t, c.CommitOffset(ctx, "g", "orders", 0, "bad"), "invalid position")
	prefix = ""
	require.NoError(t, c.db.Exec("UPDATE mqueue_records SET headers = ?", []byte("not json")).Error)
	_, err = c.Read(ctx, "orders", 0, "", 2)
	require.ErrorContains(t, err, "orders/0")
	m := &member{c: c}
	cl := &claim{m: m, tp: tp}
	_, err = cl.fetch(ctx)
	require.ErrorContains(t, err, "decode headers")
	require.ErrorContains(t, cl.Commit(ctx, "bad"), "invalid position")
	prefix = "SELECT member_id FROM mqueue_claims"
	require.ErrorIs(t, cl.Commit(ctx, "0"), errSQLFault)
	prefix = "SELECT next_seq FROM mqueue_offsets"
	_, err = m.newClaim(ctx, tp)
	require.ErrorIs(t, err, errSQLFault)
	prefix = "SELECT next_seq FROM mqueue_partitions"
	m.start = mqueue.StartLatest
	_, err = m.newClaim(ctx, tp)
	require.ErrorIs(t, err, errSQLFault)
	prefix = "DELETE FROM mqueue_records"
	_, err = c.deleteExpired(ctx, tp, time.Now().UnixNano())
	require.ErrorIs(t, err, errSQLFault)
	c.dialect = oracle
	prefix = "SELECT COUNT(*) FROM ALL_TABLES"
	require.ErrorIs(t, c.checkTables(ctx), errSQLFault)
}

func TestMemberStorageFailures(t *testing.T) {
	ctx := t.Context()
	c := newConn(t, testDBs[0], map[string]int{"orders": 1}, 0)
	var log bytes.Buffer
	c.logger = slog.New(slog.NewTextHandler(&log, nil))
	m := &member{c: c, id: "member", group: "group", topics: []string{"orders"}, session: time.Minute, heartbeat: time.Hour, owned: map[topicPartition]*partitionRun{}}
	tp := topicPartition{"orders", 0}
	prefix := ""
	interceptSQL(t, c.db, func(q string, tx *gorm.DB) {
		if prefix != "" && strings.HasPrefix(q, prefix) {
			tx.AddError(errSQLFault)
		}
	})
	require.NoError(t, m.join(ctx))
	for _, prefix = range []string{"UPDATE mqueue_members", "DELETE FROM mqueue_members", "UPDATE mqueue_claims", "SELECT topic, part FROM mqueue_claims"} {
		require.ErrorIs(t, m.renew(ctx), errSQLFault, prefix)
	}
	prefix = "SELECT member_id, topics"
	m.sync(ctx)
	require.Contains(t, log.String(), "consumer group assignment failed")
	prefix = "SELECT topic, COUNT(*)"
	_, err := m.assignment(ctx)
	require.ErrorIs(t, err, errSQLFault)
	for _, prefix = range []string{"DELETE FROM mqueue_claims", "INSERT INTO mqueue_claims"} {
		_, err = m.tryClaim(ctx, tp)
		require.ErrorIs(t, err, errSQLFault)
	}
	prefix = "DELETE FROM mqueue_claims"
	m.release(ctx, tp)
	require.Contains(t, log.String(), "release partition lock failed")
	m.leave(ctx)
	require.Contains(t, log.String(), "leave consumer group failed")
	prefix = "SELECT COUNT(*) FROM mqueue_members"
	require.ErrorIs(t, m.renew(ctx), errSQLFault)
	prefix = "INSERT INTO mqueue_members"
	require.ErrorIs(t, m.renew(ctx), errSQLFault)
	c.clock.query = "SELECT missing_clock"
	c.clock.synced = time.Time{}
	prefix = "SELECT missing_clock"
	require.ErrorIs(t, m.join(ctx), errSQLFault)
	require.ErrorIs(t, m.renew(ctx), errSQLFault)
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	m.owned[tp] = &partitionRun{cancel: cancel, done: make(chan struct{})}
	m.lastRenew = time.Now().Add(-2 * m.session)
	m.sync(ctx)
	require.ErrorIs(t, child.Err(), context.Canceled)
	require.True(t, m.owned[tp].stopping)
	m.sync(child)
}

type namedDialect struct {
	gorm.Dialector
	name string
}

func (d namedDialect) Name() string { return d.name }

type missingOracleView struct{ error }

func (missingOracleView) Code() int { return oraTableNotFound }

func TestDialectPreflight(t *testing.T) {
	for _, tc := range []struct {
		name, driver string
		values       []any
		want         string
	}{{"mysql strict", "mysql", []any{"ANSI,STRICT_ALL_TABLES"}, ""}, {"mysql relaxed", "mysql", []any{"ANSI"}, "not strict"}, {"mysql unavailable", "mysql", []any{errSQLFault}, "database unavailable"}, {"postgres durable", "postgres", []any{"on"}, ""}, {"postgres async", "postgres", []any{"off"}, "synchronous_commit is off"}, {"postgres unavailable", "postgres", []any{errSQLFault}, "database unavailable"}, {"sqlserver durable", "sqlserver", []any{"DISABLED", 0}, ""}, {"sqlserver forced", "sqlserver", []any{"FORCED"}, "delayed durability is forced"}, {"sqlserver nocount", "sqlserver", []any{"DISABLED", 512}, "nocount is on"}, {"sqlserver durability unavailable", "sqlserver", []any{errSQLFault}, "database unavailable"}, {"sqlserver options unavailable", "sqlserver", []any{"DISABLED", errSQLFault}, "database unavailable"}, {"oracle durable", "oracle", []any{"WAIT"}, ""}, {"oracle async", "oracle", []any{"NOWAIT"}, "commit_wait is nowait"}, {"oracle missing view", "oracle", []any{missingOracleView{errSQLFault}}, ""}, {"oracle unavailable", "oracle", []any{errSQLFault}, "database unavailable"}, {"unknown driver", "unknown", nil, "not supported"}, {"sqlite mode unavailable", "sqlite", []any{errSQLFault}, "database unavailable"}, {"sqlite timeout unavailable", "sqlite", []any{"wal", errSQLFault}, "database unavailable"}, {"sqlite sync unavailable", "sqlite", []any{"wal", 5000, errSQLFault}, "database unavailable"}} {
		t.Run(tc.name, func(t *testing.T) {
			db, err := sqliteEnv(t, sqliteParams).DB("queue", "default")
			require.NoError(t, err)
			db = db.Session(&gorm.Session{})
			db.Dialector = namedDialect{db.Dialector, tc.driver}
			i := 0
			interceptSQL(t, db, func(_ string, tx *gorm.DB) {
				require.Less(t, i, len(tc.values))
				v := tc.values[i]
				i++
				if err, ok := v.(error); ok {
					tx.AddError(err)
					return
				}
				tx.Statement.SQL.Reset()
				tx.Statement.SQL.WriteString("SELECT ?")
				tx.Statement.Vars = []any{v}
			})
			_, err = checkDialect(db)
			if tc.want != "" {
				require.ErrorContains(t, err, tc.want)
			} else {
				require.NoError(t, err)
			}
			require.Equal(t, len(tc.values), i)
		})
	}
	require.Contains(t, mysql.timeSQL(), "UTC_TIMESTAMP")
}
