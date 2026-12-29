package mdb_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/mysql"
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
		{"open timeout", "a", "master", mdb.ConnConfig{Driver: sqlite.Name, DSN: ":memory:", OpenTimeout: -1}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := mdb.Config{tt.group: {tt.conn: tt.cfg}}.Validate()
			require.Error(t, err)
			got, addErr := m.AddConn(t.Context(), tt.group, tt.conn, tt.cfg)
			require.Nil(t, got)
			require.EqualError(t, addErr, err.Error())
		})
	}
}

// TestURLDSN 验证 URL 形式的 DSN 写错时在打开连接前就报错，错误里不带 DSN 的内容。
func TestURLDSN(t *testing.T) {
	validate := func(driver, dsn string) error {
		return mdb.Config{"shop": {"master": {Driver: driver, DSN: dsn}}}.Validate()
	}
	for _, password := range []string{"s3/cret", "s3?cret", "s3#cret", "12/cret", "12?cret", "12#cret", "p@s3/cret", "s3%cret"} {
		t.Run(password, func(t *testing.T) {
			err := validate("url_dialect", "postgres://app:"+password+"@db:5432/shop?sslmode=disable")
			require.ErrorContains(t, err, "database.shop.master.dsn: not a valid URL, percent-encode")
			require.NotContains(t, err.Error(), "cret")
		})
	}
	for _, dsn := range []string{
		"postgres://app:p%2Fss@db:5432/shop?sslmode=disable",
		"postgres://app:p@ss@db:5432/shop",
		"postgres://db/shop?user=app@corp&password=x",
		"oracle://app:x@db:1521/FREEPDB1?alterSession=\"CURRENT_SCHEMA=shop\"",
		"host=db password=a/b dbname=shop",
		"file:///data/a@b.db",
	} {
		require.NoError(t, validate("url_dialect", dsn), dsn)
	}
	// MySQL 的连接串不是 URL，密码以 // 开头时只是看着像
	require.NoError(t, validate(mysql.Name, "root://s3/cret@tcp(127.0.0.1:3306)/shop"))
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
func (d invalidDriver) Dialector(ctx context.Context, dsn string) gorm.Dialector {
	return invalidDialect{d.Driver.Dialector(ctx, dsn)}
}

// Apply 模拟驱动配置错误，此时 gorm.Open 尚未创建 DB。
func (invalidDialect) Apply(*gorm.Config) error { return assert.AnError }

func init() {
	mdb.Register("invalid_dialect", invalidDriver{})
	mdb.Register("url_dialect", sqlite.Driver{})
}

func TestDialectFailure(t *testing.T) {
	m := newManager(t, nil)
	c, err := m.AddConn(t.Context(), "test", "primary", mdb.ConnConfig{Driver: "invalid_dialect", DSN: "unused"})
	require.ErrorIs(t, err, assert.AnError)
	require.Nil(t, c)
	_, err = m.AddConn(t.Context(), "test", "primary", memory())
	require.NoError(t, err)
}
