package postgres_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

func TestRegistered(t *testing.T) {
	cfg := mdb.Config{"test": {"primary": {Driver: postgres.Name, DSN: "unused"}}}
	require.NoError(t, cfg.Validate())
}

func TestUseStatement(t *testing.T) {
	tests := []struct {
		name     string
		database string
		want     string
		wantErr  string
	}{
		{name: "lower case", database: "tenant_1", want: `SELECT set_config('search_path', '"tenant_1"'::regnamespace::text, false)`},
		{name: "case-sensitive", database: "Tenant_1", want: `SELECT set_config('search_path', '"Tenant_1"'::regnamespace::text, false)`},
		{name: "double quote is doubled", database: `a"b`, want: `SELECT set_config('search_path', '"a""b"'::regnamespace::text, false)`},
		{name: "single quote is doubled", database: `a'b`, want: `SELECT set_config('search_path', '"a''b"'::regnamespace::text, false)`},
		{name: "backslash uses an E string", database: `a\b`, want: `SELECT set_config('search_path', E'"a\\b"'::regnamespace::text, false)`},
		{name: "63 bytes", database: strings.Repeat("a", 63), want: `SELECT set_config('search_path', '"` + strings.Repeat("a", 63) + `"'::regnamespace::text, false)`},
		{name: "more than 63 bytes", database: strings.Repeat("a", 64), wantErr: "postgres: schema name longer than 63 bytes"},
		{name: "empty", database: "", wantErr: "postgres: empty schema name"},
		{name: "NUL", database: "a\x00b", wantErr: "postgres: schema name contains NUL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := postgres.Driver{}.UseStatement(tt.database)
			if tt.wantErr != "" {
				assert.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestDSNRejectsLongSchema(t *testing.T) {
	_, err := postgres.Driver{}.DSNWithDatabase("postgres://localhost/app", strings.Repeat("a", 64))
	require.EqualError(t, err, "postgres: schema name longer than 63 bytes")
}

func TestDSNWithDatabase(t *testing.T) {
	tests := []struct {
		name     string
		dsn      string
		database string
	}{
		{name: "URL", dsn: "postgres://app:secret@db.example.com:5433/shop?sslmode=disable&application_name=api", database: "tenant_1"},
		{name: "postgresql:// prefix", dsn: "postgresql://app:secret@db.example.com:5433/shop?sslmode=disable", database: "tenant_1"},
		{name: "URL replaces an existing search_path", dsn: "postgres://app:secret@db.example.com:5433/shop?sslmode=disable&search_path=public", database: "Tenant_2"},
		{name: "keyword/value", dsn: "host=db.example.com port=5433 user=app password='se cret' dbname=shop sslmode=disable", database: "tenant_1"},
		{name: "keyword/value replaces an existing search_path", dsn: "host=db.example.com port=5433 user=app password=secret dbname=shop sslmode=disable search_path=public ", database: "Tenant_2"},
		{name: "keyword/value ending with an escaped space", dsn: `host=db.example.com user=app password=abc\ `, database: "tenant_1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := postgres.Driver{}.DSNWithDatabase(tt.dsn, tt.database)
			require.NoError(t, err)

			// 重新解析：search_path 换成目标 schema（加引号，保留大小写），其他参数不变
			want, err := pgconn.ParseConfig(tt.dsn)
			require.NoError(t, err)
			cfg, err := pgconn.ParseConfig(got)
			require.NoError(t, err)
			assert.Equal(t, `"`+tt.database+`"`, cfg.RuntimeParams["search_path"])
			assert.Equal(t, want.Host, cfg.Host)
			assert.Equal(t, want.Port, cfg.Port)
			assert.Equal(t, want.User, cfg.User)
			assert.Equal(t, want.Password, cfg.Password)
			assert.Equal(t, want.Database, cfg.Database)
			delete(want.RuntimeParams, "search_path")
			delete(cfg.RuntimeParams, "search_path")
			assert.Equal(t, want.RuntimeParams, cfg.RuntimeParams)
		})
	}

	_, err := postgres.Driver{}.DSNWithDatabase("postgres://app@localhost/shop", "")
	assert.EqualError(t, err, "postgres: empty schema name")
	_, err = postgres.Driver{}.DSNWithDatabase("postgres://%zz", "tenant_1")
	assert.ErrorContains(t, err, "postgres: parse dsn: ")
}

// TestDSNWithDatabaseNotApplied 验证加上的 search_path 会被原 DSN 的结尾吞掉时返回错误，
// 不返回解析得了、但连上后 search_path 不是目标 schema 的 DSN。
func TestDSNWithDatabaseNotApplied(t *testing.T) {
	tests := []struct {
		name    string
		dsn     string
		wantErr []string
	}{
		{
			name:    "trailing backslash",
			dsn:     `host=db.example.com user=app search_path=public password=abc\`,
			wantErr: []string{"postgres: parse dsn: ", "invalid backslash"},
		},
		{
			name:    "unclosed quote",
			dsn:     `host=db.example.com user=app application_name='api`,
			wantErr: []string{"postgres: parse dsn: ", "unterminated quoted string"},
		},
		{
			name:    "empty sslmode at the end",
			dsn:     `host=db.example.com user=app sslmode=`,
			wantErr: []string{`postgres: dsn with schema "tenant_1": `, "sslmode is invalid"},
		},
		{
			name:    "empty value at the end",
			dsn:     `host=db.example.com user=app search_path=public password=`,
			wantErr: []string{`postgres: dsn with schema "tenant_1": search_path is not applied, check the end of the dsn`},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := postgres.Driver{}.DSNWithDatabase(tt.dsn, "tenant_1")
			require.Error(t, err)
			for _, w := range tt.wantErr {
				assert.ErrorContains(t, err, w)
			}
			assert.Empty(t, got)
		})
	}
}

// TestDSNWithDatabaseSpecialNames 验证 schema 名里的引号、反斜杠、空格等字符在两种格式里都能原样设置进去。
func TestDSNWithDatabaseSpecialNames(t *testing.T) {
	dsns := map[string]string{
		"URL":           "postgres://app:secret@db.example.com:5433/shop?sslmode=disable",
		"keyword/value": "host=db.example.com port=5433 user=app password=secret dbname=shop sslmode=disable",
	}
	names := []string{`a'b`, `a''b`, `a\b`, `a\'b`, `a"b`, "a b", "a=b", "a&b?c#d", "a%20b", "库名"}
	for format, dsn := range dsns {
		for _, name := range names {
			t.Run(format+"/"+name, func(t *testing.T) {
				got, err := postgres.Driver{}.DSNWithDatabase(dsn, name)
				require.NoError(t, err)
				cfg, err := pgconn.ParseConfig(got)
				require.NoError(t, err)
				assert.Equal(t, `"`+strings.ReplaceAll(name, `"`, `""`)+`"`, cfg.RuntimeParams["search_path"])
				assert.Equal(t, "db.example.com", cfg.Host)
				assert.Equal(t, "secret", cfg.Password)
			})
		}
	}
}

// TestDialector 验证创建 Dialector 时不连接数据库，保留 gorm 方言的可选接口，查询写明列名。
func TestDialector(t *testing.T) {
	const dsn = "postgres://app:secret@db.example.com:5433/shop?sslmode=disable"
	d := postgres.Driver{}.Dialector(t.Context(), dsn)
	assert.Equal(t, "postgres", d.Name())
	assert.Implements(t, (*gorm.SavePointerDialectorInterface)(nil), d)
	assert.Implements(t, (*gorm.ErrorTranslator)(nil), d)

	db, err := gorm.Open(d, &gorm.Config{DryRun: true, DisableAutomaticPing: true})
	require.NoError(t, err)
	type product struct {
		ID   int64
		Name string
	}
	sql := db.Take(&product{}).Statement.SQL.String()
	assert.Equal(t, `SELECT "products"."id","products"."name" FROM "products" LIMIT $1`, sql)
	assert.Len(t, db.NamingStrategy.IndexName("products", strings.Repeat("a", 80)), 63, "PostgreSQL truncates longer identifiers")
}

// TestOpenCanceled 验证服务器不应答启动消息时，开池随 ctx 结束并断开连接。
func TestOpenCanceled(t *testing.T) {
	mdbtest.Unresponsive(t, postgres.Name, func(addr string) string {
		return "postgres://app:secret@" + addr + "/shop?sslmode=disable"
	})
}
