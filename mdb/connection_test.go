package mdb_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlite"
)

// testDriver 借助 SQLite 的临时表模拟仅在当前物理连接上生效的选库操作。
type testDriver struct{ sqlite.Driver }

const testDriverName = "test_switch"

func init() { mdb.Register(testDriverName, testDriver{}) }

var errName = errors.New("test: invalid name")

// UseStatement 用临时表记录库名，模拟缺失的库和无效库名。
func (testDriver) UseStatement(name string) (string, error) {
	switch name {
	case "":
		return "", errName
	case "missing":
		return "SELECT * FROM missing_table", nil
	}
	return "CREATE TEMP TABLE IF NOT EXISTS selected (name TEXT); DELETE FROM selected; INSERT INTO selected VALUES ('" + strings.ReplaceAll(name, "'", "''") + "')", nil
}

// DSNWithDatabase 用单独的 SQLite 文件模拟派生配置。
func (testDriver) DSNWithDatabase(dsn, name string) (string, error) {
	if name == "" {
		return "", errName
	}
	return dsn + "." + name, nil
}

func clusterConfig() mdb.ConnConfig {
	cfg := memory()
	cfg.Driver = testDriverName
	return cfg
}

func TestWithDatabase(t *testing.T) {
	cfg := mdb.ConnConfig{Driver: testDriverName, DSN: filepath.Join(t.TempDir(), "base"), MaxOpenConns: 7, MaxIdleConns: 2, ConnMaxLifetime: 30, ConnMaxIdleTime: 10}
	var opens int
	m := newManager(t, mdb.Config{"biz": {"default": cfg}}, mdb.WithGormConfig(func(*gorm.Config) { opens++ }))
	base := m.MustConn("biz", "default")
	derived, err := base.WithDatabase("shop_01")
	require.NoError(t, err)
	want := cfg
	want.DSN += ".shop_01"
	assert.Equal(t, want, derived)
	derived.MaxOpenConns = 1
	other, err := base.WithDatabase("shop_02")
	require.NoError(t, err)
	assert.Equal(t, cfg.DSN+".shop_02", other.DSN)
	assert.Equal(t, cfg.MaxOpenConns, other.MaxOpenConns)
	assert.Equal(t, 1, opens, "deriving a config must not create a pool")
	dedicated, err := m.AddConn(t.Context(), "biz", "shop_01", derived)
	require.NoError(t, err)
	assert.Equal(t, 2, opens)
	assert.NotSame(t, pool(t, base), pool(t, dedicated))
	assert.Equal(t, 1, pool(t, dedicated).Stats().MaxOpenConnections)
	_, err = base.WithDatabase("")
	require.ErrorIs(t, err, errName)
}

// TestUse 验证切库只影响当前连接。默认写事务及显式事务结束后仍能看到临时表。
func TestUse(t *testing.T) {
	t.Run("default", func(t *testing.T) { testUse(t, false) })
	t.Run("prepared statements", func(t *testing.T) { testUse(t, true) })
}

func testUse(t *testing.T, prepare bool) {
	m := newManager(t, mdb.Config{"biz": {"cluster": clusterConfig()}}, mdb.WithGormConfig(func(cfg *gorm.Config) { cfg.PrepareStmt = prepare }))
	c := m.MustConn("biz", "cluster")
	p := pool(t, c)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	type memo struct {
		ID   int64
		Text string
	}
	var saved *gorm.DB
	for _, name := range []string{"shop-01", "second's shop"} {
		err := c.DB().WithContext(ctx).Connection(func(pinned *gorm.DB) error {
			raw := pinned.Statement.ConnPool
			db, err := c.Use(pinned, name)
			require.NoError(t, err)
			saved = db
			require.Same(t, c.DB().Config.ConnPool, pinned.Config.ConnPool)
			require.Same(t, raw, db.Config.ConnPool)
			require.Same(t, raw, db.Statement.ConnPool)
			require.Equal(t, 1, p.Stats().InUse)
			require.NoError(t, db.Exec("CREATE TEMP TABLE IF NOT EXISTS memos (id INTEGER PRIMARY KEY, text TEXT)").Error)
			require.NoError(t, db.Create(&memo{Text: name}).Error)
			require.ErrorIs(t, db.Transaction(func(tx *gorm.DB) error {
				require.NoError(t, tx.Create(&memo{Text: name}).Error)
				_, err := c.Use(tx, "another")
				require.ErrorIs(t, err, mdb.ErrInvalidConnection)
				return assert.AnError
			}), assert.AnError)
			var count int64
			require.NoError(t, db.Model(&memo{}).Where("text = ?", name).Count(&count).Error)
			require.EqualValues(t, 1, count)
			var selected string
			require.NoError(t, db.Raw("SELECT name FROM selected").Scan(&selected).Error)
			require.Equal(t, name, selected)
			return nil
		})
		require.NoError(t, err)
		require.Zero(t, p.Stats().InUse)
		require.ErrorIs(t, saved.Exec("SELECT 1").Error, sql.ErrConnDone)
	}
}

func TestUseRejectsInvalidSessions(t *testing.T) {
	m := newManager(t, mdb.Config{"biz": {"a": clusterConfig(), "b": clusterConfig()}})
	a, b := m.MustConn("biz", "a"), m.MustConn("biz", "b")
	for _, db := range []*gorm.DB{nil, {}, a.DB(), a.DB().WithContext(t.Context())} {
		got, err := a.Use(db, "shop")
		require.Nil(t, got)
		require.ErrorIs(t, err, mdb.ErrInvalidConnection)
	}
	require.NoError(t, b.DB().Connection(func(pinned *gorm.DB) error {
		_, err := a.Use(pinned, "shop")
		require.ErrorIs(t, err, mdb.ErrInvalidConnection)
		_, err = b.Use(pinned.Session(&gorm.Session{DryRun: true}), "shop")
		require.ErrorIs(t, err, mdb.ErrInvalidConnection)
		failed := pinned.Session(&gorm.Session{})
		failed.Error = assert.AnError
		_, err = b.Use(failed, "shop")
		require.ErrorIs(t, err, assert.AnError)
		return nil
	}))
}

func TestUseFailure(t *testing.T) {
	m := newManager(t, mdb.Config{"biz": {"a": clusterConfig()}})
	c := m.MustConn("biz", "a")
	for _, tt := range []struct {
		name    string
		message string
	}{{"", errName.Error()}, {"missing", "no such table"}} {
		err := c.DB().Connection(func(pinned *gorm.DB) error {
			db, err := c.Use(pinned, tt.name)
			require.Nil(t, db)
			return err
		})
		require.ErrorContains(t, err, tt.message)
		require.Zero(t, pool(t, c).Stats().InUse)
	}
	require.Panics(t, func() {
		_ = c.DB().Connection(func(pinned *gorm.DB) error {
			_, err := c.Use(pinned, "shop")
			require.NoError(t, err)
			panic("application panic")
		})
	})
	require.Zero(t, pool(t, c).Stats().InUse)
}

// TestLogger 确保库名只出现在本次会话的日志中，用户自定义的日志器保持不变。
func TestLogger(t *testing.T) {
	var buf bytes.Buffer
	out := slog.New(slog.NewJSONHandler(&buf, nil))
	m := newManager(t, mdb.Config{"biz": {"a": clusterConfig()}}, mdb.WithLogger(out))
	c := m.MustConn("biz", "a")
	require.NoError(t, c.DB().Connection(func(pinned *gorm.DB) error {
		db, err := c.Use(pinned, "shop")
		require.NoError(t, err)
		return db.Transaction(func(tx *gorm.DB) error {
			require.Error(t, tx.Exec("SELECT * FROM nope").Error)
			return nil
		})
	}))
	assert.Contains(t, buf.String(), `"database":"shop"`)
	assert.Contains(t, buf.String(), `"connection":"a"`)
	assert.Contains(t, buf.String(), `"group":"biz"`)
	buf.Reset()
	require.Error(t, c.DB().Exec("SELECT * FROM nope").Error)
	assert.NotContains(t, buf.String(), `"database"`)
	buf.Reset()
	require.Error(t, c.DB().Connection(func(pinned *gorm.DB) error {
		_, err := c.Use(pinned, "missing")
		return err
	}))
	assert.Contains(t, buf.String(), `"database":"missing"`)
	assert.NotContains(t, buf.String(), `"database":"shop"`)

	custom := logger.NewSlogLogger(out, logger.Config{LogLevel: logger.Error})
	require.NoError(t, c.DB().Session(&gorm.Session{Logger: custom}).Connection(func(pinned *gorm.DB) error {
		db, err := c.Use(pinned, "shop")
		require.NoError(t, err)
		require.Same(t, custom, db.Logger)
		return nil
	}))
	m = newManager(t, mdb.Config{"biz": {"a": clusterConfig()}},
		mdb.WithGormConfig(func(cfg *gorm.Config) { cfg.Logger = custom }),
		mdb.WithGormConfig(nil),
		mdb.WithGormConfig(func(cfg *gorm.Config) { require.Same(t, custom, cfg.Logger) }))
	c = m.MustConn("biz", "a")
	require.NoError(t, c.DB().Connection(func(pinned *gorm.DB) error {
		db, err := c.Use(pinned, "shop")
		require.NoError(t, err)
		require.Same(t, custom, db.Logger)
		return nil
	}))
}

// TestDebugLogger 验证启用 debug 时正常执行的 SQL 按 DEBUG 记，失败的级别不变；没启用时不记。
func TestDebugLogger(t *testing.T) {
	var buf bytes.Buffer
	level := new(slog.LevelVar)
	level.Set(slog.LevelDebug)
	out := slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: level, AddSource: true}))
	m := newManager(t, mdb.Config{"biz": {"a": clusterConfig()}}, mdb.WithLogger(out))
	c := m.MustConn("biz", "a")
	last := func() map[string]any {
		t.Helper()
		lines := bytes.Split(bytes.TrimSpace(buf.Bytes()), []byte("\n"))
		buf.Reset()
		var entry map[string]any
		require.NoError(t, json.Unmarshal(lines[len(lines)-1], &entry))
		return entry
	}

	require.NoError(t, c.DB().Exec("SELECT ?", "pen").Error)
	entry := last()
	assert.Equal(t, "DEBUG", entry["level"])
	assert.Equal(t, `SELECT "pen"`, entry["trace"].(map[string]any)["sql"])
	assert.Contains(t, entry["source"].(map[string]any)["file"], "connection_test.go")

	require.NoError(t, c.DB().Connection(func(pinned *gorm.DB) error {
		db, err := c.Use(pinned, "shop")
		require.NoError(t, err)
		return db.Exec("SELECT 1").Error
	}))
	entry = last()
	assert.Equal(t, "DEBUG", entry["level"])
	assert.Equal(t, "shop", entry["database"])

	require.ErrorIs(t, c.DB().Table("sqlite_master").Where("name = ?", "nope").Take(&map[string]any{}).Error, gorm.ErrRecordNotFound)
	assert.Equal(t, "DEBUG", last()["level"])
	require.Error(t, c.DB().Exec("SELECT * FROM nope").Error)
	assert.Equal(t, "ERROR", last()["level"])
	require.NoError(t, c.DB().Session(&gorm.Session{Logger: logger.Discard}).Exec("SELECT 1").Error)
	assert.Empty(t, buf.String())

	level.Set(slog.LevelInfo)
	require.NoError(t, c.DB().Exec("SELECT 1").Error)
	assert.Empty(t, buf.String())
	require.NoError(t, c.DB().Debug().Exec("SELECT 1").Error) // 单次打开，仍是 INFO
	assert.Equal(t, "INFO", last()["level"])
}

// TestNowFunc 验证 GORM 自动写的时间默认用 UTC，不随进程的时区变化，可以被 WithGormConfig 覆盖。
// SQLite 把时间存成带时区的文本，时区不同就不能比较。
func TestNowFunc(t *testing.T) {
	local := time.Local
	time.Local = time.FixedZone("UTC+8", 8*60*60)
	t.Cleanup(func() { time.Local = local })
	type note struct {
		ID        uint
		DeletedAt gorm.DeletedAt
	}

	m := newManager(t, mdb.Config{"biz": {"a": memory()}})
	db := m.MustConn("biz", "a").DB()
	require.NoError(t, db.AutoMigrate(&note{}))
	require.NoError(t, db.Create(&note{ID: 1}).Error)
	require.NoError(t, db.Delete(&note{ID: 1}).Error)
	var n int64
	require.NoError(t, db.Unscoped().Model(&note{}).Where("deleted_at <= ?", time.Now().UTC()).Count(&n).Error)
	require.EqualValues(t, 1, n)

	fixed := time.Date(2026, 1, 2, 3, 4, 5, 0, time.Local)
	m = newManager(t, mdb.Config{"biz": {"a": memory()}},
		mdb.WithGormConfig(func(cfg *gorm.Config) { cfg.NowFunc = func() time.Time { return fixed } }))
	require.Equal(t, fixed, m.MustConn("biz", "a").DB().NowFunc())
}
