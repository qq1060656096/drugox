//go:build integration

package database

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// settingsError 打开 env 上的连接，返回第一次用到它（读 topic）时检查设置的错误：
// 除了 SQLite，设置都在第一次用到时检查，打开时不连数据库。
func settingsError(t *testing.T, db testDB, dsn string) error {
	t.Helper()
	c, err := open(db.openEnv(t, dsn, true))
	require.NoError(t, err, "open does not connect")
	t.Cleanup(func() { assert.NoError(t, c.Close()) })
	_, err = c.Topics(t.Context(), []string{"orders"})
	return err
}

// testClock 检查 c 的时钟跟着数据库的时钟走：数据库的时钟比本机快一小时时，now 也快一小时。
func testClock(t *testing.T, c *conn, d dialect) {
	t.Helper()
	var micros int64
	require.NoError(t, c.db.Raw(d.timeSQL()).Scan(&micros).Error)
	assert.WithinDuration(t, time.UnixMicro(micros), c.clock.now(), 200*time.Millisecond, "now follows the database clock")

	// 假装数据库的时钟比本机快一小时：在查出的微秒数上加一小时。Oracle 的 SQL 从子查询里取值，加在 FROM 前面
	q := d.timeSQL()
	if i := strings.LastIndex(q, " FROM ("); i >= 0 {
		q = q[:i] + " + 3600000000" + q[i:]
	} else {
		q += " + 3600000000"
	}
	c.clock.query = q
	c.clock.synced = time.Time{}
	require.NoError(t, c.clock.sync(t.Context(), c.db))
	assert.WithinDuration(t, time.UnixMicro(micros).Add(time.Hour), c.clock.now(), time.Second)
}
