package sqlite_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlite"
)

type note struct {
	ID   int64
	Text string
}

func TestRegistered(t *testing.T) {
	cfg := mdb.Config{"test": {"primary": {Driver: sqlite.Name, DSN: "unused"}}}
	require.NoError(t, cfg.Validate())
}

func TestUseNotSupported(t *testing.T) {
	_, err := sqlite.Driver{}.UseStatement("t1")
	assert.ErrorIs(t, err, mdb.ErrUseNotSupported)
	_, err = sqlite.Driver{}.DSNWithDatabase("app.db", "t1")
	assert.ErrorIs(t, err, mdb.ErrUseNotSupported)
}

// TestConn 验证 sqlite 连接可以直接读写，固定物理连接后也不支持切库。
func TestConn(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "app.db") + "?_journal_mode=WAL&_busy_timeout=5000"
	m, err := mdb.New(t.Context(), mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: dsn, MaxOpenConns: 4}}})
	require.NoError(t, err)
	defer m.Close()

	ctx := t.Context()
	require.NoError(t, m.Ping(ctx))
	db := m.MustConn("local", "default").DB().WithContext(ctx)
	require.NoError(t, db.AutoMigrate(&note{}))
	require.NoError(t, db.Create(&note{Text: "hello"}).Error)
	var got note
	require.NoError(t, db.First(&got).Error)
	assert.Equal(t, note{ID: 1, Text: "hello"}, got)

	c := m.MustConn("local", "default")
	require.NoError(t, db.Connection(func(pinned *gorm.DB) error {
		got, err := c.Use(pinned, "t1")
		require.Nil(t, got)
		require.ErrorIs(t, err, mdb.ErrUseNotSupported)
		return nil
	}))
	_, err = c.WithDatabase("t1")
	require.ErrorIs(t, err, mdb.ErrUseNotSupported)
}

// TestOpenFailure 验证打不开数据库文件时 New 报错：目录不存在时错误里带目录和文件路径，不带参数。
func TestOpenFailure(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "no_such_dir")
	file := filepath.Join(dir, "app.db")
	for _, dsn := range []string{file + "?_journal_mode=WAL", "file:" + file + "?cache=shared"} {
		m, err := mdb.New(t.Context(), mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: dsn}}})
		require.EqualError(t, err, fmt.Sprintf(`mdb: open local.default: sqlite: directory %q of database file %q does not exist`, dir, file), dsn)
		assert.Nil(t, m)
	}

	// 目录在、文件打不开（是个目录）时仍是 go-sqlite3 的错误
	m, err := mdb.New(t.Context(), mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: t.TempDir()}}})
	require.ErrorContains(t, err, "mdb: open local.default: ")
	assert.NotContains(t, err.Error(), "does not exist")
	assert.Nil(t, m)
}

// TestMemory 验证内存库不检查目录。
func TestMemory(t *testing.T) {
	for _, dsn := range []string{":memory:", "file::memory:?cache=shared", "file:test.db?mode=memory&cache=shared"} {
		m, err := mdb.New(t.Context(), mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: dsn}}})
		require.NoError(t, err, dsn)
		require.NoError(t, m.Ping(t.Context()), dsn)
		require.NoError(t, m.Close())
	}
}
