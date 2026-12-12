package sqlserver_test

import (
	"strings"
	"testing"

	"github.com/microsoft/go-mssqldb/msdsn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	gormsqlserver "gorm.io/driver/sqlserver"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/sqlserver"
)

func TestRegistered(t *testing.T) {
	assert.Contains(t, mdb.Drivers(), sqlserver.Name)
}

func TestUseStatement(t *testing.T) {
	tests := []struct {
		name     string
		database string
		want     string
		wantErr  string
	}{
		{name: "plain database name", database: "tenant_1", want: "USE [tenant_1]"},
		{name: "closing bracket is doubled", database: "a]b", want: "USE [a]]b]"},
		{name: "injection string is treated as a whole database name", database: "a]; DROP DATABASE [b", want: "USE [a]]; DROP DATABASE [b]"},
		{name: "128 characters", database: strings.Repeat("库", 128), want: "USE [" + strings.Repeat("库", 128) + "]"},
		{name: "more than 128 characters", database: strings.Repeat("a", 129), wantErr: "sqlserver: database name longer than 128 characters"},
		{name: "empty", database: "", wantErr: "sqlserver: empty database name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sqlserver.Driver{}.UseStatement(tt.database)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDSNWithDatabase(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
	}{
		{name: "URL without a database name", dsn: "sqlserver://sa:p%40ss@db.example.com:1433?encrypt=disable&app+name=api"},
		{name: "URL replaces an existing database name", dsn: "sqlserver://sa:secret@db.example.com:1433?database=old&encrypt=disable"},
		{name: "URL parameter name in upper case", dsn: "sqlserver://sa:secret@db.example.com:1433?Database=old&encrypt=disable"},
		{name: "URL with an instance name", dsn: "sqlserver://sa:secret@db.example.com/SQLEXPRESS?encrypt=disable"},
		{name: "ADO", dsn: "server=db.example.com,1433;user id=sa;password=secret;encrypt=disable"},
		{name: "ADO replaces initial catalog", dsn: "server=db.example.com;user id=sa;password=\"se;cret\";initial catalog=old;"},
		{name: "ODBC", dsn: "odbc:server=db.example.com;user id=sa;password={se;cret};database=old"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sqlserver.Driver{}.DSNWithDatabase(tt.dsn, "tenant_1")
			require.NoError(t, err)

			// 重新解析：库名换了，其他参数不变
			want, err := msdsn.Parse(tt.dsn)
			require.NoError(t, err)
			cfg, err := msdsn.Parse(got)
			require.NoError(t, err)
			assert.Equal(t, "tenant_1", cfg.Database)
			assert.Equal(t, want.Host, cfg.Host)
			assert.Equal(t, want.Instance, cfg.Instance)
			assert.Equal(t, want.Port, cfg.Port)
			assert.Equal(t, want.User, cfg.User)
			assert.Equal(t, want.Password, cfg.Password)
			assert.Equal(t, want.Encryption, cfg.Encryption)
			assert.Equal(t, want.AppName, cfg.AppName)
		})
	}

	_, err := sqlserver.Driver{}.DSNWithDatabase("sqlserver://sa@localhost", "")
	assert.EqualError(t, err, "sqlserver: empty database name")
	_, err = sqlserver.Driver{}.DSNWithDatabase("sqlserver://sa@localhost?encrypt=disable&encrypt=true", "tenant_1")
	assert.ErrorContains(t, err, "sqlserver: parse dsn: ")
	// 原 DSN 能解析（msdsn 把没闭合的引号当成值的一部分），但加上库名后被引号吞进 server，端口变得无效：
	// 返回错误，不返回坏掉的 DSN
	_, err = sqlserver.Driver{}.DSNWithDatabase(`server="db.example.com,1433`, "tenant_1")
	assert.ErrorContains(t, err, `sqlserver: dsn with database "tenant_1": invalid tcp port`)
}

// TestDSNWithDatabaseNotApplied 验证原 DSN 末尾有没闭合的引号时返回错误：
// 加上的库名会被吞进前一个参数的值里，DSN 仍然能解析，但连的是原来的库或默认库。
func TestDSNWithDatabaseNotApplied(t *testing.T) {
	tests := []struct {
		name string
		dsn  string
	}{
		{name: "ADO without a database name", dsn: `server=db.example.com;user id=sa;app name="api`},
		{name: "ADO keeps the old database", dsn: `server=db.example.com;database=public;app name="api`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := sqlserver.Driver{}.DSNWithDatabase(tt.dsn, "tenant_1")
			require.EqualError(t, err, `sqlserver: dsn with database "tenant_1": database is not applied, check the quotes in the dsn`)
			assert.Empty(t, got)
		})
	}
}

// TestDSNWithDatabaseSpecialNames 验证库名里的引号、花括号、分号等字符在三种格式里都能原样设置进去。
func TestDSNWithDatabaseSpecialNames(t *testing.T) {
	dsns := map[string]string{
		"URL":  "sqlserver://sa:secret@db.example.com:1433?encrypt=disable",
		"ADO":  "server=db.example.com;user id=sa;password=secret",
		"ODBC": "odbc:server=db.example.com;user id=sa;password=secret",
	}
	names := []string{`a"b`, `a""b`, `a}b`, `a{b}`, "a;b", "a=b", "a'b", "a b", "库名", "a&b?c#d", "a%20b"}
	for format, dsn := range dsns {
		for _, name := range names {
			t.Run(format+"/"+name, func(t *testing.T) {
				got, err := sqlserver.Driver{}.DSNWithDatabase(dsn, name)
				require.NoError(t, err)
				cfg, err := msdsn.Parse(got)
				require.NoError(t, err)
				assert.Equal(t, name, cfg.Database)
				assert.Equal(t, "db.example.com", cfg.Host)
				assert.Equal(t, "secret", cfg.Password)
			})
		}
	}
}

// TestDialector 验证 Dialector 返回带着原 DSN 的 gorm SQL Server 方言，创建时不连接数据库。
func TestDialector(t *testing.T) {
	const dsn = "sqlserver://sa:secret@db.example.com:1433?database=shop"
	d := sqlserver.Driver{}.Dialector(dsn)
	require.IsType(t, &gormsqlserver.Dialector{}, d)
	assert.Equal(t, "sqlserver", d.Name())
	assert.Equal(t, dsn, d.(*gormsqlserver.Dialector).DSN)
}
