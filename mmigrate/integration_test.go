//go:build integration

package mmigrate

import (
	"database/sql"
	"fmt"
	"net/url"
	"testing"
	"time"

	_ "github.com/godror/godror"        // 注册 database/sql 的 godror 驱动，建、删 Oracle 用户用
	_ "github.com/jackc/pgx/v5/stdlib"  // 注册 database/sql 的 pgx 驱动，建、删 schema 用
	_ "github.com/microsoft/go-mssqldb" // 注册 database/sql 的 sqlserver 驱动，建、删库用
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/testutil"
	"github.com/qq1060656096/drugox/mdb"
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

// TestIntegrationPostgresMissingSchema 验证 search_path 指向不存在的 schema 时，Up 报出 schema 名和要先建它：连接本身不报错，
// PostgreSQL 建表时的错误里也没有名字。建好后照常执行。
func TestIntegrationPostgresMissingSchema(t *testing.T) {
	ctx := testContext(t)
	dsn := testutil.PostgresDSN(t)
	admin := openAdmin(t, "pgx", dsn)
	schema := testutil.RandomName(t, "drugox_mmigrate")
	b := backend{driver: "postgres", dsn: dsn}
	mgr := openManager(t, mdb.Config{"default": {"default": {Driver: "postgres", DSN: targetDSN(t, b, schema)}}})
	m, _ := newMigrator(mgr, mapMigrations(map[string]string{"000001_20261210_create_notes.note._.sql": "CREATE TABLE notes (id INTEGER);"}))

	require.EqualError(t, m.Up(ctx, Filter{}), "mmigrate: prepare mmigrate_applied on postgres default.default: "+
		"no schema in search_path (\""+schema+"\") exists or is usable by this user, create it first with CREATE SCHEMA")

	adminExec(t, admin, "CREATE SCHEMA "+schema, "DROP SCHEMA IF EXISTS "+schema+" CASCADE")
	require.NoError(t, m.Up(ctx, Filter{}))
	assertHistory(t, ctx, b, mgr, defaultTarget, "note 20261210_create_notes")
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

// TestIntegrationSQLServerSchemas 验证两个应用用不同的默认 schema 共用一个库、又看得到对方的表时，各用各的记录表：
// 对方的记录表和它有没有 checksum 列都不影响自己。
func TestIntegrationSQLServerSchemas(t *testing.T) {
	ctx := testContext(t)
	dsn := testutil.SQLServerDSN(t)
	admin := openAdmin(t, "sqlserver", dsn)
	database := testutil.RandomName(t, "drugox_mmigrate")
	adminExec(t, admin, "CREATE DATABASE "+database, "ALTER DATABASE "+database+" SET SINGLE_USER WITH ROLLBACK IMMEDIATE; DROP DATABASE "+database)
	login := func(schema string) string { // 建一个默认 schema 是 schema 的登录，返回用它连到 database 的 DSN
		name, password := database+"_"+schema, "Drugox-"+testutil.RandomName(t, "Pw")
		adminExec(t, admin, "CREATE LOGIN "+name+" WITH PASSWORD = '"+password+"'", "DROP LOGIN "+name)
		_, err := admin.Exec("USE " + database + "; EXEC('CREATE SCHEMA " + schema + "'); CREATE USER " + name + " WITH DEFAULT_SCHEMA = " + schema +
			"; ALTER ROLE db_datareader ADD MEMBER " + name + "; ALTER ROLE db_ddladmin ADD MEMBER " + name + "; ALTER ROLE db_datawriter ADD MEMBER " + name + "; USE master")
		require.NoError(t, err)
		u, err := url.Parse(dsn)
		require.NoError(t, err)
		u.User = url.UserPassword(name, password)
		q := u.Query()
		q.Set("database", database)
		u.RawQuery = q.Encode()
		return u.String()
	}
	b := backend{driver: "sqlserver"}
	files := mapMigrations(map[string]string{"000001_20261210_create_notes.note._.sql": "CREATE TABLE notes (id INTEGER);"})
	up := func(dsn string) {
		mgr := openManager(t, mdb.Config{"default": {"default": {Driver: "sqlserver", DSN: dsn}}})
		m, _ := newMigrator(mgr, files)
		statuses, err := m.Status(ctx, Filter{})
		require.NoError(t, err)
		assert.Equal(t, []int{1}, statuses[0].Pending)
		require.NoError(t, m.Up(ctx, Filter{}))
		assertHistory(t, ctx, b, mgr, defaultTarget, "note 20261210_create_notes")
	}
	up(login("a"))
	second := login("b")
	up(second)

	// b 的记录表是早先建的，没有 checksum 列；a 的有
	mgr := openManager(t, mdb.Config{"default": {"default": {Driver: "sqlserver", DSN: second}}})
	require.NoError(t, mgr.MustDefault().DB().Exec("ALTER TABLE mmigrate_applied DROP COLUMN checksum").Error)
	m, _ := newMigrator(mgr, files)
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	require.NoError(t, statuses[0].Err)
	require.NoError(t, m.Up(ctx, Filter{}))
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

// TestIntegrationOracleCompileErrors 验证编译有错的存储过程、触发器让迁移报错、不写记录：Oracle 照样建出对象，只返回一个警告。
// 独立库和共享连接上的库都验证；改好后重新 Up 从这个迁移接着执行。
func TestIntegrationOracleCompileErrors(t *testing.T) {
	dsn := testutil.OracleDSN(t)
	admin := openAdmin(t, "godror", dsn)
	b := backend{driver: "oracle", dsn: dsn, newDatabase: func(t *testing.T) string {
		name := testutil.RandomName(t, "drugox_mmigrate")
		adminExec(t, admin, "CREATE USER "+name+" NO AUTHENTICATION QUOTA UNLIMITED ON USERS", "DROP USER "+name+" CASCADE")
		return name
	}}
	block := func(body string) string {
		return "-- +mmigrate StatementBegin\n" + body + "\n-- +mmigrate StatementEnd\n"
	}
	const first, second = "000001_20261210_create_notes.note._.sql", "000002_20261211_create_code.note._.sql"
	tests := []struct{ name, broken, fixed string }{
		{"procedure", "CREATE OR REPLACE PROCEDURE touch_notes AS BEGIN UPDATE missing SET id = 1; END;", "CREATE OR REPLACE PROCEDURE touch_notes AS BEGIN UPDATE notes SET id = 1; END;"},
		{"trigger", "CREATE OR REPLACE TRIGGER notes_id BEFORE INSERT ON notes FOR EACH ROW BEGIN missing; END;", "CREATE OR REPLACE TRIGGER notes_id BEFORE INSERT ON notes FOR EACH ROW BEGIN :NEW.id := 7; END;"},
	}
	for _, tt := range tests {
		for _, shared := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s shared %t", tt.name, shared), func(t *testing.T) {
				ctx := testContext(t)
				database := b.newDatabase(t)
				tg, conn := defaultTarget, mdb.ConnConfig{Driver: "oracle", DSN: dsn}
				var opts []Option
				if shared {
					tg.Database = database
					opts = append(opts, WithDatabases(tg.Group, tg.Conn, database))
				} else {
					conn.DSN = targetDSN(t, b, database)
				}
				mgr := openManager(t, mdb.Config{tg.Group: {tg.Conn: conn}})
				up := func(code string) error {
					return New(mgr, mapMigrations(map[string]string{first: "CREATE TABLE notes (id INTEGER);\nINSERT INTO notes (id) VALUES (1);\n", second: block(code)}), opts...).Up(ctx, Filter{})
				}
				err := up(tt.broken)
				require.ErrorContains(t, err, "version 000002 ("+second+"): statement 1: ORA-24344")
				assertHistory(t, ctx, b, mgr, tg, "note 20261210_create_notes")
				require.NoError(t, up(tt.fixed))
				assertHistory(t, ctx, b, mgr, tg, "note 20261210_create_notes", "note 20261211_create_code")
			})
		}
	}
}

// openAdmin 用 database/sql 打开一个建库、删库用的连接，测试结束时关闭。
func openAdmin(t *testing.T, driverName, dsn string) *sql.DB {
	t.Helper()
	db, err := sql.Open(driverName, dsn)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// adminExec 执行 create，测试结束时执行 drop。连接关闭后服务器要过一会儿才结束会话，SQL Server 这时不让删登录，所以失败时重试。
func adminExec(t *testing.T, admin *sql.DB, create, drop string) {
	t.Helper()
	_, err := admin.Exec(create)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.EventuallyWithT(t, func(c *assert.CollectT) {
			_, err := admin.Exec(drop)
			assert.NoError(c, err)
		}, 30*time.Second, 100*time.Millisecond)
	})
}
