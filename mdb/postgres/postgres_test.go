package postgres_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

func TestRegistered(t *testing.T) {
	assert.Contains(t, mdb.Drivers(), postgres.Name)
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

// TestValidateLongSchema 验证超过 PostgreSQL 标识符长度的 schema 名在 Validate 时就报错。
func TestValidateLongSchema(t *testing.T) {
	long := strings.Repeat("a", 64)
	err := mdb.Config{"business": {"pg_1": {Driver: postgres.Name, DSN: "postgres://localhost/app", DBNames: []string{long}}}}.Validate()
	require.ErrorIs(t, err, mdb.ErrInvalidName)
	assert.EqualError(t, err, `database.business.pg_1.db_names[0]: mdb: invalid name "`+long+`": postgres: schema name longer than 63 bytes`)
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
