package oracle_test

import (
	"strings"
	"testing"

	"github.com/godror/godror/dsn"
	gormoracle "github.com/oracle-samples/gorm-oracle/oracle"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/oracle"
)

func TestRegistered(t *testing.T) {
	assert.Contains(t, mdb.Drivers(), oracle.Name)
}

func TestUseStatement(t *testing.T) {
	tests := []struct {
		name     string
		database string
		want     string
		wantErr  string
	}{
		{name: "converted to upper case", database: "tenant_1", want: `ALTER SESSION SET CURRENT_SCHEMA = "TENANT_1"`},
		{name: "already upper case", database: "TENANT_1", want: `ALTER SESSION SET CURRENT_SCHEMA = "TENANT_1"`},
		{name: "may start with a digit", database: "1tenant", want: `ALTER SESSION SET CURRENT_SCHEMA = "1TENANT"`},
		{name: "128 bytes", database: strings.Repeat("a", 128), want: `ALTER SESSION SET CURRENT_SCHEMA = "` + strings.Repeat("A", 128) + `"`},
		{name: "more than 128 bytes", database: strings.Repeat("a", 129), wantErr: "oracle: schema name longer than 128 bytes"},
		{name: "double quote", database: `a"b`, wantErr: `oracle: schema name contains " or NUL`},
		{name: "NUL", database: "a\x00b", wantErr: `oracle: schema name contains " or NUL`},
		{name: "empty", database: "", wantErr: "oracle: empty schema name"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := oracle.Driver{}.UseStatement(tt.database)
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
		name             string
		dsn              string
		wantAlterSession [][2]string
	}{
		{
			name:             "logfmt",
			dsn:              `user="scott" password="ti ger" connectString="dbhost:1521/orclpdb1"`,
			wantAlterSession: [][2]string{{"CURRENT_SCHEMA", `"TENANT_1"`}},
		},
		{
			name:             "URL",
			dsn:              "oracle://scott:tiger@dbhost:1521/orclpdb1?standaloneConnection=1",
			wantAlterSession: [][2]string{{"CURRENT_SCHEMA", `"TENANT_1"`}},
		},
		{
			name: "replaces an existing CURRENT_SCHEMA and keeps other alterSession entries",
			dsn:  `user="scott" password="tiger" connectString="dbhost:1521/orclpdb1" alterSession="NLS_DATE_FORMAT=YYYY-MM-DD" alterSession="current_schema=OLD"`,
			wantAlterSession: [][2]string{
				{"NLS_DATE_FORMAT", "YYYY-MM-DD"},
				{"CURRENT_SCHEMA", `"TENANT_1"`},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := oracle.Driver{}.DSNWithDatabase(tt.dsn, "tenant_1")
			require.NoError(t, err)

			// 重新解析：加上了 CURRENT_SCHEMA，其他参数不变
			want, err := dsn.Parse(tt.dsn)
			require.NoError(t, err)
			p, err := dsn.Parse(got)
			require.NoError(t, err)
			assert.Equal(t, tt.wantAlterSession, p.AlterSession)
			assert.Equal(t, want.Username, p.Username)
			assert.Equal(t, want.Password.Secret(), p.Password.Secret())
			assert.Equal(t, want.ConnectString, p.ConnectString)
			assert.Equal(t, want.StandaloneConnection, p.StandaloneConnection)
		})
	}

	_, err := oracle.Driver{}.DSNWithDatabase(`user="scott"`, "")
	assert.EqualError(t, err, "oracle: empty schema name")
	for _, s := range []string{
		"oracle://scott@%zz/orclpdb1",                      // URL 里的转义不合法
		`user="scott" connectString="dbhost:1521/orclpdb1`, // logfmt 的引号没闭合
	} {
		_, err = oracle.Driver{}.DSNWithDatabase(s, "tenant_1")
		assert.ErrorContains(t, err, "oracle: parse dsn: ", s)
	}
}

// TestDialector 验证 Dialector 返回带着原 DSN、名字不加引号的 gorm-oracle 方言，创建时不连接数据库。
func TestDialector(t *testing.T) {
	const s = `user="scott" password="tiger" connectString="dbhost:1521/orclpdb1"`
	d := oracle.Driver{}.Dialector(s)
	require.IsType(t, &gormoracle.Dialector{}, d)
	assert.Equal(t, "oracle", d.Name())
	assert.Equal(t, s, d.(*gormoracle.Dialector).DataSourceName)
	assert.True(t, d.(*gormoracle.Dialector).SkipQuoteIdentifiers)
}
