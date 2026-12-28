//go:build integration

package postgres_test

import (
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib" // 注册 database/sql 的 pgx 驱动，建、删 schema 用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/postgres"
)

// TestIntegrationUse 用共用的切库套件验证 PostgreSQL 驱动：每个租户是一个 schema。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.PostgresDSN(t)
	admin, err := sql.Open("pgx", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })

	mdbtest.Run(t, mdbtest.Backend{
		Driver: postgres.Name,
		DSN:    dsn,
		NewDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mdb")
			ident := `"` + name + `"`
			_, err := admin.Exec("CREATE SCHEMA " + ident)
			require.NoError(t, err)
			t.Cleanup(func() {
				_, err := admin.Exec("DROP SCHEMA IF EXISTS " + ident + " CASCADE")
				assert.NoError(t, err)
			})
			_, err = admin.Exec("CREATE TABLE " + ident + ".items (id BIGSERIAL PRIMARY KEY, owner VARCHAR(64) NOT NULL)")
			require.NoError(t, err)
			_, err = admin.Exec("INSERT INTO "+ident+".items (owner) VALUES ($1)", name)
			require.NoError(t, err)
			return name
		},
		CurrentDatabase: "SELECT current_schema()",
		ConnID:          "SELECT pg_backend_pid()",
	})
}
