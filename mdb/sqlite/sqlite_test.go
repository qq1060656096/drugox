package sqlite_test

import (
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
	assert.Contains(t, mdb.Drivers(), sqlite.Name)
}

func TestUseNotSupported(t *testing.T) {
	_, err := sqlite.Driver{}.UseStatement("t1")
	assert.ErrorIs(t, err, mdb.ErrUseNotSupported)
	_, err = sqlite.Driver{}.DSNWithDatabase("app.db", "t1")
	assert.ErrorIs(t, err, mdb.ErrUseNotSupported)

	err = mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: "app.db", DBNames: []string{"t1"}}}}.Validate()
	require.ErrorIs(t, err, mdb.ErrUseNotSupported)
	assert.EqualError(t, err, `database.local.default.db_names: mdb: use not supported by driver "sqlite"`)
}

// TestConn 验证 sqlite 连接可以当单库使用，不能登记库、不能 Use。
func TestConn(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "app.db") + "?_journal_mode=WAL&_busy_timeout=5000"
	m, err := mdb.New(mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: dsn, MaxOpenConns: 4}}})
	require.NoError(t, err)
	defer m.Close()

	ctx := t.Context()
	require.NoError(t, m.Ping(ctx))
	db := m.MustConn("local", "default").WithContext(ctx)
	require.NoError(t, db.AutoMigrate(&note{}))
	require.NoError(t, db.Create(&note{Text: "hello"}).Error)
	var got note
	require.NoError(t, db.First(&got).Error)
	assert.Equal(t, note{ID: 1, Text: "hello"}, got)

	err = m.AddDatabase("local", "default", "t1")
	require.ErrorIs(t, err, mdb.ErrUseNotSupported)
	assert.EqualError(t, err, `mdb: use not supported by driver "sqlite" (local.default)`)

	err = m.Use(ctx, "local", "t1", func(*gorm.DB) error {
		assert.Fail(t, "the callback should not be called")
		return nil
	})
	assert.ErrorIs(t, err, mdb.ErrDatabaseNotFound)

	// 迁移目标就是这个文件
	targets, err := m.Targets("local")
	require.NoError(t, err)
	assert.Equal(t, []mdb.Target{{Group: "local", Conn: "default"}}, targets)
	targetDSN, err := m.TargetDSN(targets[0])
	require.NoError(t, err)
	assert.Equal(t, dsn, targetDSN)
}

// TestOpenFailure 验证打不开数据库文件时 New 报错。
func TestOpenFailure(t *testing.T) {
	dsn := filepath.Join(t.TempDir(), "no_such_dir", "app.db")
	m, err := mdb.New(mdb.Config{"local": {"default": {Driver: sqlite.Name, DSN: dsn}}})
	require.ErrorContains(t, err, "mdb: open local.default: ")
	assert.Nil(t, m)
}
