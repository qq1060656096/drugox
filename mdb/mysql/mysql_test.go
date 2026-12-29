package mysql_test

import (
	"log/slog"
	"strings"
	"testing"

	gosqlmysql "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/mysql"
)

func TestRegistered(t *testing.T) {
	cfg := mdb.Config{"test": {"primary": {Driver: mysql.Name, DSN: "unused"}}}
	require.NoError(t, cfg.Validate())
}

func TestUseStatement(t *testing.T) {
	tests := []struct {
		name     string
		database string
		want     string
		wantErr  bool
	}{
		{name: "plain database name", database: "test_data_1", want: "USE `test_data_1`"},
		{name: "backtick is doubled", database: "a`b", want: "USE `a``b`"},
		{name: "injection string is treated as a whole database name", database: "a`; USE `b", want: "USE `a``; USE ``b`"},
		{name: "empty database name", database: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mysql.Driver{}.UseStatement(tt.database)
			if tt.wantErr {
				assert.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDSNWithDatabase(t *testing.T) {
	tests := []struct {
		name     string
		dsn      string
		database string
		wantErr  bool
	}{
		{name: "DSN without a database name", dsn: "root:secret@tcp(127.0.0.1:43306)/?parseTime=true&multiStatements=true", database: "test_data_1"},
		{name: "replaces an existing database name", dsn: "root:secret@tcp(127.0.0.1:43306)/old?parseTime=true&multiStatements=true", database: "test_data_2"},
		{name: "special characters in the password", dsn: "root:p@ss/w:rd@tcp(db.example.com:3306)/?parseTime=true&multiStatements=true", database: "test_data_3"},
		{name: "invalid DSN", dsn: "not a dsn", database: "test_data_1", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := mysql.Driver{}.DSNWithDatabase(tt.dsn, tt.database)
			if tt.wantErr {
				assert.ErrorContains(t, err, "mysql: parse dsn: ")
				return
			}
			require.NoError(t, err)

			// 重新解析：库名换了，其他参数不变
			want, err := gosqlmysql.ParseDSN(tt.dsn)
			require.NoError(t, err)
			want.DBName = tt.database
			cfg, err := gosqlmysql.ParseDSN(got)
			require.NoError(t, err)
			assert.Equal(t, want, cfg)
			assert.True(t, cfg.ParseTime)
			assert.True(t, cfg.MultiStatements)
		})
	}
}

// TestDialector 验证包装后的方言保留 gorm 用到的可选接口，创建时不连接数据库。
func TestDialector(t *testing.T) {
	d := mysql.Driver{}.Dialector(t.Context(), "root:secret@tcp(127.0.0.1:43306)/shop?parseTime=true")
	assert.Equal(t, "mysql", d.Name())
	assert.Implements(t, (*gorm.SavePointerDialectorInterface)(nil), d)
	assert.Implements(t, (*gorm.ErrorTranslator)(nil), d)
}

// TestInvalidDSN 验证 DSN 写错时打开连接返回错误，错误里不带密码：漏写 tcp 时，密码里 @ 后面的一段会被当成网络名。
func TestInvalidDSN(t *testing.T) {
	const unknownNetwork = "mysql: unknown network in dsn, write it as user:password@tcp(host:port)/dbname"
	for dsn, want := range map[string]string{
		"root:p@s3cret(127.0.0.1:3306)/shop":  unknownNetwork,
		"root:s3cret(127.0.0.1:3306)/shop":    unknownNetwork,
		"root:p@s3cret/shop":                  unknownNetwork,
		"root:s3cret@127.0.0.1:3306/shop":     unknownNetwork,
		"root:s3cret@tcp(127.0.0.1:3306)":     "mysql: parse dsn: invalid DSN: missing the slash separating the database name",
		"root:s3cret@tcp(127.0.0.1:3306/shop": "mysql: parse dsn: invalid DSN: network address not terminated (missing closing brace)",
	} {
		t.Run(dsn, func(t *testing.T) {
			_, err := mdb.New(t.Context(), mdb.Config{"default": {"default": {Driver: mysql.Name, DSN: dsn}}}, mdb.WithLogger(slog.New(slog.DiscardHandler)))
			assert.EqualError(t, err, "mdb: open default.default: "+want)
		})
	}
}

func TestInvalidDatabaseNames(t *testing.T) {
	d := mysql.Driver{}
	for _, name := range []string{"", "a\x00b", strings.Repeat("a", 65)} {
		_, useErr := d.UseStatement(name)
		_, dsnErr := d.DSNWithDatabase("root@tcp(localhost)/", name)
		require.Error(t, useErr)
		require.EqualError(t, dsnErr, useErr.Error())
	}
	_, err := d.UseStatement(strings.Repeat("库", 64))
	require.NoError(t, err)
}

// TestOpenCanceled 验证服务器不应答握手时，开池随 ctx 结束并断开连接。
func TestOpenCanceled(t *testing.T) {
	mdbtest.Unresponsive(t, mysql.Name, func(addr string) string { return "app:secret@tcp(" + addr + ")/shop" })
}
