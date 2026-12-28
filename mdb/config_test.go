package mdb_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlite"
)

func TestConfig(t *testing.T) {
	m := newManager(t, nil)
	for _, tt := range []struct {
		name, group, conn string
		cfg               mdb.ConnConfig
	}{
		{"group", " ", "master", memory()},
		{"connection", "a", "", memory()},
		{"driver", "a", "master", mdb.ConnConfig{DSN: "unused"}},
		{"dsn", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: " "}},
		{"idle", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", MaxIdleConns: -1}},
		{"open", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", MaxOpenConns: -1}},
		{"lifetime", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", ConnMaxLifetime: -1}},
		{"idle time", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", ConnMaxIdleTime: -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := mdb.Config{tt.group: {tt.conn: tt.cfg}}.Validate()
			require.Error(t, err)
			got, addErr := m.AddConn(tt.group, tt.conn, tt.cfg)
			require.Nil(t, got)
			require.EqualError(t, addErr, err.Error())
		})
	}
}

func TestRegister(t *testing.T) {
	require.Panics(t, func() { mdb.Register("nil_driver", nil) })
	require.Panics(t, func() { mdb.Register("", sqlite.Driver{}) })
	require.Panics(t, func() { mdb.Register(sqlite.Name, sqlite.Driver{}) })
}

// invalidDriver 在尝试连接数据库前就拒绝方言配置。
type invalidDriver struct{ sqlite.Driver }
type invalidDialect struct{ gorm.Dialector }

// Dialector 返回用于测试配置失败的方言。
func (d invalidDriver) Dialector(dsn string) gorm.Dialector {
	return invalidDialect{d.Driver.Dialector(dsn)}
}

// Apply 模拟驱动配置错误，此时 gorm.Open 尚未创建 DB。
func (invalidDialect) Apply(*gorm.Config) error { return assert.AnError }

func init() { mdb.Register("invalid_dialect", invalidDriver{}) }

func TestDialectFailure(t *testing.T) {
	m := newManager(t, nil)
	c, err := m.AddConn("test", "primary", mdb.ConnConfig{Driver: "invalid_dialect", DSN: "unused"})
	require.ErrorIs(t, err, assert.AnError)
	require.Nil(t, c)
	_, err = m.AddConn("test", "primary", memory())
	require.NoError(t, err)
}
