package mdb_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mdb"
)

// jsonLogger 返回把日志按 JSON 写进 buf 的 logger。
func jsonLogger(buf *bytes.Buffer) *slog.Logger {
	return slog.New(slog.NewJSONHandler(buf, nil))
}

// takeTarget 取出 buf 里唯一一条日志的 group、connection、database 字段（日志里没有的不在结果里），然后清空 buf。
func takeTarget(t *testing.T, buf *bytes.Buffer) map[string]any {
	t.Helper()
	defer buf.Reset()
	line := strings.TrimSpace(buf.String())
	require.NotEmpty(t, line, "a log line is expected")
	require.NotContains(t, line, "\n", "only one log line is expected")
	var all map[string]any
	require.NoError(t, json.Unmarshal([]byte(line), &all))
	target := map[string]any{}
	for _, key := range []string{"group", "connection", "database"} {
		if v, ok := all[key]; ok {
			target[key] = v
		}
	}
	return target
}

// failSQL 在 db 上执行一条必然失败的语句，让 gorm 记一条错误日志。
func failSQL(t *testing.T, db *gorm.DB) {
	t.Helper()
	require.Error(t, db.Exec("SELECT * FROM nope").Error)
}

// TestSQLLogTarget 验证 SQL 日志带着语句所在的分组、连接和库。
func TestSQLLogTarget(t *testing.T) {
	var buf bytes.Buffer
	dir := t.TempDir()
	m := newManager(t, mdb.Config{
		"default":  {"default": sqliteConn(dir, "public.db")},
		"business": {"cluster_1": sqliteConn(dir, "cluster.db", "shop_1", "shop_2", missingPrefix+"shop")},
	}, mdb.WithLogger(jsonLogger(&buf)))

	pool := map[string]any{"group": "business", "connection": "cluster_1"}
	in := func(database string) map[string]any {
		return map[string]any{"group": "business", "connection": "cluster_1", "database": database}
	}
	use := func(t *testing.T, database string, fn func(tx *gorm.DB)) {
		t.Helper()
		require.NoError(t, m.Use(t.Context(), "business", database, func(tx *gorm.DB) error {
			fn(tx)
			return nil
		}))
	}

	t.Run("a connection pool logs its group and connection", func(t *testing.T) {
		failSQL(t, m.MustConn("business", "cluster_1"))
		assert.Equal(t, pool, takeTarget(t, &buf))
	})

	t.Run("statements inside Use also log the database", func(t *testing.T) {
		for _, database := range []string{"shop_1", "shop_2"} {
			use(t, database, func(tx *gorm.DB) { failSQL(t, tx) })
			assert.Equal(t, in(database), takeTarget(t, &buf))
		}
	})

	t.Run("a transaction inside Use keeps the database", func(t *testing.T) {
		use(t, "shop_1", func(tx *gorm.DB) {
			require.Error(t, tx.Transaction(func(tx *gorm.DB) error {
				return tx.Exec("SELECT * FROM nope").Error
			}))
		})
		assert.Equal(t, in("shop_1"), takeTarget(t, &buf))
	})

	t.Run("a failed switch statement logs the database", func(t *testing.T) {
		err := m.Use(t.Context(), "business", missingPrefix+"shop", func(*gorm.DB) error { return nil })
		require.Error(t, err)
		assert.Equal(t, in(missingPrefix+"shop"), takeTarget(t, &buf))
	})

	t.Run("another connection used inside Use is not labelled with that database", func(t *testing.T) {
		use(t, "shop_1", func(tx *gorm.DB) {
			failSQL(t, m.MustDefault().WithContext(tx.Statement.Context))
		})
		assert.Equal(t, map[string]any{"group": "default", "connection": "default"}, takeTarget(t, &buf))
	})

	t.Run("the database does not stick to the pool after Use", func(t *testing.T) {
		use(t, "shop_1", func(*gorm.DB) {})
		failSQL(t, m.MustConn("business", "cluster_1"))
		assert.Equal(t, pool, takeTarget(t, &buf))
	})
}

// TestSQLLogReplacedLogger 验证 WithGormConfig 换掉的日志器原样使用，Use 里也不换回来。
func TestSQLLogReplacedLogger(t *testing.T) {
	var ours, theirs bytes.Buffer
	replaced := logger.NewSlogLogger(jsonLogger(&theirs), logger.Config{LogLevel: logger.Error})
	m := newManager(t, mdb.Config{"business": {"cluster_1": sqliteConn(t.TempDir(), "cluster.db", "shop_1")}},
		mdb.WithLogger(jsonLogger(&ours)),
		mdb.WithGormConfig(func(c *gorm.Config) { c.Logger = replaced }))

	require.NoError(t, m.Use(t.Context(), "business", "shop_1", func(tx *gorm.DB) error {
		failSQL(t, tx)
		return nil
	}))
	assert.Empty(t, ours.String())
	assert.Empty(t, takeTarget(t, &theirs))
}
