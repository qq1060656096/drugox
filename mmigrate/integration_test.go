//go:build integration

package mmigrate

import (
	"database/sql"
	"testing"

	_ "github.com/godror/godror"        // 注册 database/sql 的 godror 驱动，建、删 Oracle 用户用
	_ "github.com/jackc/pgx/v5/stdlib"  // 注册 database/sql 的 pgx 驱动，建、删 schema 用
	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	_ "github.com/qq1060656096/drugox/mdb/mysql"     // 注册 mdb 的 mysql 驱动
	_ "github.com/qq1060656096/drugox/mdb/oracle"    // 注册 mdb 的 oracle 驱动
	_ "github.com/qq1060656096/drugox/mdb/postgres"  // 注册 mdb 的 postgres 驱动
	_ "github.com/qq1060656096/drugox/mdb/sqlserver" // 注册 mdb 的 sqlserver 驱动
)

// TestIntegrationMySQL 在 MySQL 上跑共用的迁移套件。DSN 不用开 multiStatements：迁移文件会先拆成单条语句。
func TestIntegrationMySQL(t *testing.T) {
	dsn := testutil.MySQLDSN(t)
	runSuite(t, backend{
		driver: "mysql",
		dsn:    dsn,
		newDatabase: func(t *testing.T) string {
			return testutil.CreateDatabase(t, dsn, "drugox_mmigrate")
		},
	})
}

// TestIntegrationPostgres 在 PostgreSQL 上跑共用的迁移套件：每个租户是一个 schema，
// 迁移和记录表都在租户自己的 schema 里。
func TestIntegrationPostgres(t *testing.T) {
	dsn := testutil.PostgresDSN(t)
	admin := openAdmin(t, "pgx", dsn)
	runSuite(t, backend{
		driver: "postgres",
		dsn:    dsn,
		newDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mmigrate")
			ident := `"` + name + `"`
			adminExec(t, admin, "CREATE SCHEMA "+ident, "DROP SCHEMA IF EXISTS "+ident+" CASCADE")
			return name
		},
	})
}

// TestIntegrationSQLServer 在 SQL Server 上跑共用的迁移套件。
func TestIntegrationSQLServer(t *testing.T) {
	dsn := testutil.SQLServerDSN(t)
	admin := openAdmin(t, "sqlserver", dsn)
	runSuite(t, backend{
		driver: "sqlserver",
		dsn:    dsn,
		newDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mmigrate")
			ident := "[" + name + "]"
			// 连接池里可能还有停在这个库上的连接，先断开它们再删库
			adminExec(t, admin, "CREATE DATABASE "+ident,
				"ALTER DATABASE "+ident+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+ident)
			return name
		},
	})
}

// TestIntegrationOracle 在 Oracle 上跑共用的迁移套件：每个租户是一个 schema（不能登录的用户）。
func TestIntegrationOracle(t *testing.T) {
	dsn := testutil.OracleDSN(t)
	admin := openAdmin(t, "godror", dsn)
	runSuite(t, backend{
		driver: "oracle",
		dsn:    dsn,
		newDatabase: func(t *testing.T) string {
			name := testutil.RandomName(t, "drugox_mmigrate") // 不加引号，Oracle 存成大写
			adminExec(t, admin, "CREATE USER "+name+" NO AUTHENTICATION QUOTA UNLIMITED ON USERS", "DROP USER "+name+" CASCADE")
			return name
		},
	})
}

// openAdmin 用 database/sql 打开一个建库、删库用的连接，测试结束时关闭。
func openAdmin(t *testing.T, driverName, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open(driverName, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// adminExec 执行 create，测试结束时执行 drop。
func adminExec(t *testing.T, admin *sql.DB, create, drop string) {
	t.Helper()
	_, err := admin.Exec(create)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := admin.Exec(drop)
		assert.NoError(t, err)
	})
}
