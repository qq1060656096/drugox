//go:build integration

package mysql_test

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb/internal/mdbtest"
	"github.com/qq1060656096/drugox/mdb/mysql"
)

// TestIntegrationUse 用共用的切库套件验证 MySQL 驱动。
func TestIntegrationUse(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	mdbtest.Run(t, mdbtest.Backend{
		Driver: mysql.Name,
		DSN:    dsn,
		NewDatabase: func(t *testing.T) string {
			name := testutil.CreateDatabase(t, dsn, "drugox_mdb")
			db, err := sql.Open("mysql", testutil.DSNWithDatabase(t, dsn, name))
			require.NoError(t, err)
			defer db.Close()
			_, err = db.Exec("CREATE TABLE items (id BIGINT PRIMARY KEY AUTO_INCREMENT, owner VARCHAR(64) NOT NULL)")
			require.NoError(t, err)
			_, err = db.Exec("INSERT INTO items (owner) VALUES (?)", name)
			require.NoError(t, err)
			return name
		},
		CurrentDatabase: "SELECT DATABASE()",
		ConnID:          "SELECT CONNECTION_ID()",
	})
}
