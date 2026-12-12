//go:build integration

package sqlserver_test

import (
	"database/sql"
	"testing"

	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/mdbtest"
	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb/sqlserver"
)

// TestIntegrationUse 用共用的切库套件验证 SQL Server 驱动。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.SQLServerDSN(t)
	admin, err := sql.Open("sqlserver", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = admin.Close() })

	mdbtest.Run(t, mdbtest.Backend{
		Driver: sqlserver.Name,
		DSN:    dsn,
		NewDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mdb")
			ident := "[" + name + "]"
			_, err := admin.Exec("CREATE DATABASE " + ident)
			require.NoError(t, err)
			t.Cleanup(func() {
				// 连接池里可能还有停在这个库上的连接，先断开它们再删库
				_, err := admin.Exec("ALTER DATABASE " + ident + " SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE " + ident)
				assert.NoError(t, err)
			})
			_, err = admin.Exec("CREATE TABLE " + ident + ".dbo.items (id BIGINT IDENTITY(1,1) PRIMARY KEY, owner NVARCHAR(64) NOT NULL)")
			require.NoError(t, err)
			_, err = admin.Exec("INSERT INTO "+ident+".dbo.items (owner) VALUES (@p1)", name)
			require.NoError(t, err)
			return name
		},
		CurrentDatabase: "SELECT DB_NAME()",
		ConnID:          "SELECT @@SPID",
	})
}
