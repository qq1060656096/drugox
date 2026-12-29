package mmigrate

import (
	"bytes"
	"context"
	"embed"
	"fmt"
	"io/fs"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/mdb"
)

// testdata 下每个子目录是一个迁移目录：testdata/<用例>/<分组>/<迁移文件>。
//
//go:embed testdata
var testdata embed.FS

// backend 描述一个要验证迁移的数据库。suite 里的用例在每种数据库上各跑一遍：
// SQLite 在单元测试里跑（sqlite_test.go），其他数据库在集成测试里跑（integration_test.go）。
type backend struct {
	// driver 是 mdb 的驱动名，也是方言名，如 mysql。
	driver string
	// dsn 是多租户连接的 DSN，通常不带库名；为空表示驱动不能切库（如 SQLite），跳过多库用例。
	dsn string
	// newDatabase 新建一个空库（PostgreSQL、Oracle 是 schema），测试结束时删除，返回传给 WithDatabases 的库名。
	// dsn 不为空时必填。
	newDatabase func(t *testing.T) string
	// newDSN 新建一个空库，返回直接连到它的 DSN，测试结束时删除，单库用例用它配置 default.default。
	// 为 nil 时用 newDatabase 建库，再用 mdb.Connection.WithDatabase 生成 DSN。
	newDSN func(t *testing.T) string
}

// 多租户用例的分组名和连接名。
const (
	suiteGroup = "business"
	suiteConn  = "cluster_1"
)

// defaultTarget 是单库配置里唯一的目标。
var defaultTarget = Target{Group: "default", Conn: "default"}

// blockNote 是 testdata/block 里的触发器、函数返回的值，带分号，验证整块原样执行。
const blockNote = "set;by;block"

// blockChecks 是各数据库上验证 testdata/block 的语句：先执行 exec（可以为空），再用 query 读出 blockNote。
var blockChecks = map[string]struct{ exec, query string }{
	"mysql":     {exec: "INSERT INTO block_items (id) VALUES (1)", query: "SELECT note FROM block_items WHERE id = 1"},
	"sqlite":    {exec: "INSERT INTO block_items (id) VALUES (1)", query: "SELECT note FROM block_items WHERE id = 1"},
	"postgres":  {query: "SELECT block_note()"},
	"sqlserver": {query: "SELECT dbo.block_note()"},
	"oracle":    {query: "SELECT block_note FROM DUAL"},
}

// runSuite 在 b 上执行全部用例。
func runSuite(t *testing.T, b backend) {
	t.Run("single database", func(t *testing.T) { testSingleDatabase(t, b) })
	t.Run("multiple databases", func(t *testing.T) { testMultipleDatabases(t, b) })
	t.Run("status and new migration", func(t *testing.T) { testStatusAndNewMigration(t, b) })
	t.Run("invalid files", func(t *testing.T) { testInvalidFiles(t, b) })
	t.Run("skip unconfigured group", func(t *testing.T) { testSkipUnconfiguredGroup(t, b) })
	t.Run("statement block", func(t *testing.T) { testStatementBlock(t, b) })
	t.Run("failure and rerun", func(t *testing.T) { testFailureAndRerun(t, b) })
	t.Run("groups sharing a database", func(t *testing.T) { testSharedDatabase(t, b) })
	t.Run("legacy history", func(t *testing.T) { testLegacyHistory(t, b) })
	t.Run("legacy records after a rollback", func(t *testing.T) { testLegacyRollback(t, b) })
	t.Run("applied migration mismatch", func(t *testing.T) { testMismatch(t, b) })
}

// testContext 返回一分钟后超时的 ctx，避免测试卡住。
func testContext(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	t.Cleanup(cancel)
	return ctx
}

// openManager 按 cfg 创建 mdb.Manager，测试结束时关闭。
func openManager(t *testing.T, cfg mdb.Config) *mdb.Manager {
	t.Helper()
	m, err := mdb.New(t.Context(), cfg, mdb.WithLogger(slog.New(slog.DiscardHandler)))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, m.Close()) })
	return m
}

// singleDatabase 建一个空库，返回只有 default.default（直接连到这个库）的 Manager。
func singleDatabase(t *testing.T, b backend) *mdb.Manager {
	t.Helper()
	return openManager(t, mdb.Config{"default": {"default": {Driver: b.driver, DSN: singleDSN(t, b)}}})
}

// singleDSN 建一个空库，返回直接连到它的 DSN。
func singleDSN(t *testing.T, b backend) string {
	t.Helper()
	if b.newDSN != nil {
		return b.newDSN(t)
	}
	return targetDSN(t, b, b.newDatabase(t))
}

// 两个分组共用一个库的用例里，另一个分组的名字和它的目标。
const sharedGroup = "queue"

var sharedTarget = Target{Group: sharedGroup, Conn: "default"}

// sharedDatabase 建一个空库，返回 default.default 和 queue.default 都直接连到这个库的 Manager，
// 像业务库和队列库配成同一个库的项目。
func sharedDatabase(t *testing.T, b backend) *mdb.Manager {
	t.Helper()
	conn := mdb.ConnConfig{Driver: b.driver, DSN: singleDSN(t, b)}
	return openManager(t, mdb.Config{"default": {"default": conn}, sharedGroup: {"default": conn}})
}

// sharedMigrations 返回两个分组的迁移目录：default 有 n 个迁移（最多 3 个），queue 有 1 个，各建一张表，
// 两个分组都从序号 1 开始。
func sharedMigrations(n int) fstest.MapFS {
	fsys := fstest.MapFS{"queue/000001_20261201_create_shared_q.queue._.sql": {Data: []byte("CREATE TABLE shared_q (id INTEGER);\n")}}
	for i, table := range []string{"shared_a", "shared_b", "shared_c"}[:n] {
		name := fmt.Sprintf("default/%06d_2026120%d_create_%s.shop._.sql", i+1, i+1, table)
		fsys[name] = &fstest.MapFile{Data: []byte("CREATE TABLE " + table + " (id INTEGER);\n")}
	}
	return fsys
}

// legacyRow 是早先的记录表 mmigrate_history 的一行：没有分组，序号是主键。
type legacyRow struct {
	Version   int       `gorm:"primaryKey;autoIncrement:false"`
	Module    string    `gorm:"size:64;not null"`
	Name      string    `gorm:"size:255;not null"`
	AppliedAt time.Time `gorm:"not null"`
}

// TableName 返回早先的记录表名。
func (legacyRow) TableName() string { return legacyTable }

// targetDSN 用 mdb 的驱动生成直接连到库 database 的 DSN。
func targetDSN(t *testing.T, b backend, database string) string {
	t.Helper()
	m := openManager(t, mdb.Config{suiteGroup: {suiteConn: {Driver: b.driver, DSN: b.dsn}}})
	cfg, err := m.MustConn(suiteGroup, suiteConn).WithDatabase(database)
	require.NoError(t, err)
	return cfg.DSN
}

// migrationsOf 返回迁移目录 testdata/<dir>。
func migrationsOf(t *testing.T, dir string) fs.FS {
	t.Helper()
	fsys, err := fs.Sub(testdata, "testdata/"+dir)
	require.NoError(t, err)
	return fsys
}

// upTo 返回只有 fsys 里序号不超过 n 的迁移文件的迁移目录，模拟还没加后面的迁移时的代码。
func upTo(t *testing.T, fsys fs.FS, n int) fs.FS {
	t.Helper()
	out := fstest.MapFS{}
	require.NoError(t, fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		f, ok := ParseFile(d.Name())
		require.True(t, ok, path)
		if f.Version <= n {
			data, err := fs.ReadFile(fsys, path)
			require.NoError(t, err)
			out[path] = &fstest.MapFile{Data: data}
		}
		return nil
	}))
	return out
}

// mapMigrations 返回只有 default 分组、由 files（文件名 → 内容）组成的迁移目录。
func mapMigrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for name, data := range files {
		fsys["default/"+name] = &fstest.MapFile{Data: []byte(data)}
	}
	return fsys
}

// newMigrator 创建 Migrator，日志写到返回的 buffer 里。
func newMigrator(db *mdb.Manager, fsys fs.FS) (*Migrator, *bytes.Buffer) {
	var buf bytes.Buffer
	return New(db, fsys, WithLogger(slog.New(slog.NewTextHandler(&buf, nil)))), &buf
}

// in 在目标 tg 上借一个固定连接调用 fn。
func in(t *testing.T, ctx context.Context, m *mdb.Manager, tg Target, fn func(tx *gorm.DB)) {
	t.Helper()
	mg := New(m, nil)
	require.NoError(t, mg.pin(ctx, tg, func(tx *gorm.DB) error {
		fn(tx)
		return nil
	}))
}

// catalog 判断当前库里有没有某个对象：kind 是 table、index、column。
// Oracle 上 gorm-oracle 只查登录用户的对象，迁移文件里没加引号的名字又存成大写，所以直接查 ALL_* 视图。
func catalog(t *testing.T, tx *gorm.DB, driver, kind, table, name string) bool {
	t.Helper()
	if driver == "oracle" {
		const owner = "OWNER = SYS_CONTEXT('USERENV', 'CURRENT_SCHEMA')"
		var query string
		switch kind {
		case "table":
			query = "SELECT COUNT(*) FROM ALL_TABLES WHERE " + owner + " AND TABLE_NAME = UPPER(?)"
		case "index":
			query = "SELECT COUNT(*) FROM ALL_INDEXES WHERE " + owner + " AND TABLE_NAME = UPPER(?) AND INDEX_NAME = UPPER(?)"
		case "column":
			query = "SELECT COUNT(*) FROM ALL_TAB_COLUMNS WHERE " + owner + " AND TABLE_NAME = UPPER(?) AND COLUMN_NAME = UPPER(?)"
		}
		args := []any{table}
		if kind != "table" {
			args = append(args, name)
		}
		var n int64
		require.NoError(t, tx.Raw(query, args...).Row().Scan(&n))
		return n > 0
	}
	switch kind {
	case "index":
		return tx.Migrator().HasIndex(table, name)
	case "column":
		return tx.Migrator().HasColumn(table, name)
	default:
		return tx.Migrator().HasTable(table)
	}
}

// assertTables 断言目标 tg 上 want 里的表都存在、absent 里的表都不存在。
func assertTables(t *testing.T, ctx context.Context, b backend, m *mdb.Manager, tg Target, want, absent []string) {
	t.Helper()
	in(t, ctx, m, tg, func(tx *gorm.DB) {
		for _, table := range want {
			assert.True(t, catalog(t, tx, b.driver, "table", table, ""), "%v: table %s should exist", tg, table)
		}
		for _, table := range absent {
			assert.False(t, catalog(t, tx, b.driver, "table", table, ""), "%v: table %s should not exist", tg, table)
		}
	})
}

// assertHistory 断言目标 tg 的记录表里它的分组已执行的迁移正好是 want（<模块> <日期>_<名字>，按序号）。
// want 为空时表示没有记录，包括记录表还不存在。
func assertHistory(t *testing.T, ctx context.Context, b backend, m *mdb.Manager, tg Target, want ...string) {
	t.Helper()
	in(t, ctx, m, tg, func(tx *gorm.DB) {
		exists, err := hasTable(tx, b.driver, historyTable)
		require.NoError(t, err)
		var got []string
		if exists {
			var rows []historyRow
			// 列名交给 gorm 加引号，Oracle 上的列名是建表时的小写
			require.NoError(t, tx.Select("version", "module", "name").Where(&historyRow{Group: tg.Group}).
				Order(clause.OrderByColumn{Column: clause.Column{Name: "version"}}).Find(&rows).Error)
			for i, r := range rows {
				assert.Equal(t, i+1, r.Version, tg)
				got = append(got, r.Module+" "+r.Name)
			}
		}
		assert.Equal(t, want, got, tg)
	})
}

// shopHistory 是 testdata/shop 的 default 分组全部执行后的记录。
var shopHistory = []string{
	"user 20261210_create_users",
	"user 20261211_add_users_email",
	"order 20261212_create_order_settings",
	"order 20261213_add_order_settings_note",
}

func testSingleDatabase(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b)
	m, logs := newMigrator(mgr, migrationsOf(t, "shop"))

	require.NoError(t, m.Up(ctx, Filter{}))
	// 两个模块的表都建了，记录在同一张记录表里、同一条序号线上；business 的迁移没有跑到 default 库里
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"users", "order_settings"}, []string{"orders"})
	assertHistory(t, ctx, b, mgr, defaultTarget, shopHistory...)
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		// 通用文件里的两条语句都执行了
		assert.True(t, catalog(t, tx, b.driver, "column", "users", "email"))
		assert.True(t, catalog(t, tx, b.driver, "index", "users", "idx_users_email"))
		// 各数据库自己的建表文件：主键自增
		require.NoError(t, tx.Exec("INSERT INTO users (name) VALUES ('a')").Error)
		var id int64
		require.NoError(t, tx.Raw("SELECT id FROM users WHERE name = 'a'").Row().Scan(&id))
		assert.Equal(t, int64(1), id)
	})

	// 再跑一次没有变化，不报错，也没有执行任何迁移
	assert.Equal(t, 4, strings.Count(logs.String(), `msg="mmigrate applied"`))
	logs.Reset()
	require.NoError(t, m.Up(ctx, Filter{}))
	assert.NotContains(t, logs.String(), `msg="mmigrate applied"`)
	assertHistory(t, ctx, b, mgr, defaultTarget, shopHistory...)
}

func testMultipleDatabases(t *testing.T, b backend) {
	if b.dsn == "" {
		t.Skipf("skip: driver %s cannot switch databases", b.driver)
	}
	ctx := testContext(t)
	dbs := []string{b.newDatabase(t), b.newDatabase(t)}
	slices.Sort(dbs) // Targets 按库名排序
	mgr := openManager(t, mdb.Config{suiteGroup: {suiteConn: {Driver: b.driver, DSN: b.dsn}}})
	m := New(mgr, migrationsOf(t, "shop"), WithDatabases(suiteGroup, suiteConn, dbs...))
	targets := []Target{
		{Group: suiteGroup, Conn: suiteConn, Database: dbs[0]},
		{Group: suiteGroup, Conn: suiteConn, Database: dbs[1]},
	}

	// 先只处理其中一个库
	require.NoError(t, m.Up(ctx, Filter{Database: dbs[0]}))
	assertHistory(t, ctx, b, mgr, targets[0], "order 20261210_create_orders")
	assertTables(t, ctx, b, mgr, targets[1], nil, []string{"orders"})
	assertHistory(t, ctx, b, mgr, targets[1])

	require.NoError(t, m.Up(ctx, Filter{}))
	for _, tg := range targets {
		// 迁移和记录表都在租户自己的库里
		assertTables(t, ctx, b, mgr, tg, []string{"orders"}, []string{"users", "order_settings"})
		assertHistory(t, ctx, b, mgr, tg, "order 20261210_create_orders")
		in(t, ctx, mgr, tg, func(tx *gorm.DB) {
			assert.True(t, catalog(t, tx, b.driver, "index", "orders", "idx_orders_status"), tg)
		})
	}

	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{
		{Target: targets[0], Driver: b.driver, Version: 1, Latest: 1},
		{Target: targets[1], Driver: b.driver, Version: 1, Latest: 1},
	}, statuses)
}

func testStatusAndNewMigration(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b)
	shop := migrationsOf(t, "shop")

	// 代码里先只有 user 的两个迁移
	m, _ := newMigrator(mgr, upTo(t, shop, 2))

	// 还没执行过：所有迁移都待执行，Status 不建记录表
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Latest: 2, Pending: []int{1, 2},
		PendingFiles: []string{"000001_20261210_create_users.user." + b.driver + ".sql", "000002_20261211_add_users_email.user._.sql"}}}, statuses)
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		exists, err := hasTable(tx, b.driver, historyTable)
		require.NoError(t, err)
		assert.False(t, exists)
	})

	require.NoError(t, m.Up(ctx, Filter{}))
	statuses, err = m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 2, Latest: 2}}, statuses)

	// 后来 order 模块加了 000003、000004：接在同一条序号线后面待执行，Up 接着执行
	m, _ = newMigrator(mgr, shop)
	statuses, err = m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 2, Latest: 4, Pending: []int{3, 4},
		PendingFiles: []string{"000003_20261212_create_order_settings.order._.sql", "000004_20261213_add_order_settings_note.order._.sql"}}}, statuses)
	require.NoError(t, m.Up(ctx, Filter{}))
	assertHistory(t, ctx, b, mgr, defaultTarget, shopHistory...)
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		assert.True(t, catalog(t, tx, b.driver, "column", "order_settings", "note"))
	})

	// 数据库比代码新（滚动发布时的旧实例）：Up 跳过这个库，Status 照实返回
	m, logs := newMigrator(mgr, upTo(t, shop, 2))
	require.NoError(t, m.Up(ctx, Filter{}))
	assert.Contains(t, logs.String(), `level=WARN msg="mmigrate skipped: database is ahead of files" group=default conn=default database="" version=4 latest=2`)
	statuses, err = m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 4, Latest: 2}}, statuses)
}

func testInvalidFiles(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b)

	// 两个分支各加了 000002：000001 也不执行
	m, _ := newMigrator(mgr, mapMigrations(map[string]string{
		"000001_20261210_create_order_settings.order._.sql": "CREATE TABLE order_settings (id INTEGER PRIMARY KEY);",
		"000002_20261211_add_a.order._.sql":                 "ALTER TABLE order_settings ADD a INTEGER;",
		"000002_20261212_add_b.user._.sql":                  "ALTER TABLE order_settings ADD b INTEGER;",
	}))
	err := m.Up(ctx, Filter{})
	require.ErrorIs(t, err, ErrInvalidMigration)
	assert.ErrorContains(t, err, "group default: duplicate version 000002: 000002_20261211_add_a.order._.sql and 000002_20261212_add_b.user._.sql")
	assertTables(t, ctx, b, mgr, defaultTarget, nil, []string{"order_settings"})
	assertHistory(t, ctx, b, mgr, defaultTarget)
}

func testSkipUnconfiguredGroup(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b) // 只有 default 分组
	m, logs := newMigrator(mgr, migrationsOf(t, "shop"))

	require.NoError(t, m.Up(ctx, Filter{}))
	assert.Contains(t, logs.String(), `level=WARN msg="mmigrate skipped: group not configured" group=business`)
	// business 的迁移没有改去 default 库执行
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"order_settings"}, []string{"orders"})

	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 4, Latest: 4}}, statuses)

	// 明确指定没有配置的分组时没有目标库，报错，部署脚本不会以为迁移成功了
	require.ErrorIs(t, m.Up(ctx, Filter{Group: "business"}), ErrNoTarget)
}

func testStatementBlock(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b)
	m, _ := newMigrator(mgr, migrationsOf(t, "block"))

	require.NoError(t, m.Up(ctx, Filter{}))
	check, ok := blockChecks[b.driver]
	require.True(t, ok, "no block check for %s", b.driver)
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		if check.exec != "" {
			require.NoError(t, tx.Exec(check.exec).Error)
		}
		var note string
		require.NoError(t, tx.Raw(check.query).Row().Scan(&note))
		assert.Equal(t, blockNote, note)
	})
}

func testFailureAndRerun(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := singleDatabase(t, b)
	m, _ := newMigrator(mgr, migrationsOf(t, "broken"))

	// 000002 的第二条语句写错了
	err := m.Up(ctx, Filter{})
	require.Error(t, err)
	assert.ErrorContains(t, err, "mmigrate: up "+b.driver+" default.default version 000002 (000002_20261211_create_broken_bad.broken._.sql): statement 2: ")
	assertHistory(t, ctx, b, mgr, defaultTarget, "broken 20261210_create_broken_ok")
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 1, Latest: 2, Pending: []int{2},
		PendingFiles: []string{"000002_20261211_create_broken_bad.broken._.sql"}}}, statuses)

	if transactional[b.driver] {
		// 整个文件在一个事务里，第一条语句也回滚了
		assertTables(t, ctx, b, mgr, defaultTarget, []string{"broken_ok"}, []string{"broken_partial", "broken_bad"})
	} else {
		// DDL 自动提交，第一条语句已经生效：先手工修好数据库
		assertTables(t, ctx, b, mgr, defaultTarget, []string{"broken_ok", "broken_partial"}, []string{"broken_bad"})
		in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
			require.NoError(t, tx.Exec("DROP TABLE broken_partial").Error)
		})
	}

	// 改好迁移文件后重新 Up，从失败的那个迁移接着执行
	fixed, _ := newMigrator(mgr, migrationsOf(t, "broken_fixed"))
	require.NoError(t, fixed.Up(ctx, Filter{}))
	assertHistory(t, ctx, b, mgr, defaultTarget, "broken 20261210_create_broken_ok", "broken 20261211_create_broken_bad")
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"broken_ok", "broken_partial", "broken_bad"}, nil)
}

// testSharedDatabase 验证两个分组的目标是同一个库时各看各的进度：两个分组都从序号 1 开始，一个分组执行过的
// 迁移不会让另一个分组的被跳过。
func testSharedDatabase(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := sharedDatabase(t, b)
	m, _ := newMigrator(mgr, sharedMigrations(2))

	require.NoError(t, m.Up(ctx, Filter{}))
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"shared_a", "shared_b", "shared_q", historyTable}, []string{legacyTable})
	assertHistory(t, ctx, b, mgr, defaultTarget, "shop 20261201_create_shared_a", "shop 20261202_create_shared_b")
	assertHistory(t, ctx, b, mgr, sharedTarget, "queue 20261201_create_shared_q")
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{
		{Target: defaultTarget, Driver: b.driver, Version: 2, Latest: 2},
		{Target: sharedTarget, Driver: b.driver, Version: 1, Latest: 1},
	}, statuses)

	// default 加了第 3 个迁移：只有它待执行，queue 不受影响
	m, logs := newMigrator(mgr, sharedMigrations(3))
	statuses, err = m.Status(ctx, Filter{Group: "default"})
	require.NoError(t, err)
	assert.Equal(t, []int{3}, statuses[0].Pending)
	require.NoError(t, m.Up(ctx, Filter{}))
	assert.Equal(t, 1, strings.Count(logs.String(), "mmigrate applied"), logs)
	assert.NotContains(t, logs.String(), "ahead of files")
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"shared_c"}, nil)
	assertHistory(t, ctx, b, mgr, sharedTarget, "queue 20261201_create_shared_q")
}

// testLegacyHistory 验证早先的记录表 mmigrate_history（不分组）：Status 按它算进度；第一次 Up 把它的记录记到
// 先执行的分组名下，当时被跳过的另一个分组的迁移这次执行；早先的表留着。
func testLegacyHistory(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := sharedDatabase(t, b)
	// 升级前的样子：default 的两个迁移执行过，记在不分组的表里；queue 的迁移因为序号 1 已经有记录被跳过了
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Migrator().CreateTable(&legacyRow{}))
		for i, table := range []string{"shared_a", "shared_b"} {
			require.NoError(t, tx.Exec("CREATE TABLE "+table+" (id INTEGER)").Error)
			require.NoError(t, tx.Create(&legacyRow{Version: i + 1, Module: "shop", Name: fmt.Sprintf("2026120%d_create_%s", i+1, table), AppliedAt: time.Now().UTC()}).Error)
		}
	})
	m, logs := newMigrator(mgr, sharedMigrations(2))

	// Status 只读：还没有新的记录表，两个分组都按早先的表算，和升级前一样
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{
		{Target: defaultTarget, Driver: b.driver, Version: 2, Latest: 2},
		{Target: sharedTarget, Driver: b.driver, Version: 2, Latest: 1},
	}, statuses)
	assertTables(t, ctx, b, mgr, defaultTarget, []string{legacyTable}, []string{historyTable, "shared_q"})

	require.NoError(t, m.Up(ctx, Filter{}))
	assert.Contains(t, logs.String(), "mmigrate imported the records of mmigrate_history")
	assert.Contains(t, logs.String(), "count=2")
	assert.Equal(t, 1, strings.Count(logs.String(), "mmigrate applied"), "only the queue migration runs\n%s", logs)
	assertTables(t, ctx, b, mgr, defaultTarget, []string{"shared_q", historyTable, legacyTable}, nil)
	assertHistory(t, ctx, b, mgr, defaultTarget, "shop 20261201_create_shared_a", "shop 20261202_create_shared_b")
	assertHistory(t, ctx, b, mgr, sharedTarget, "queue 20261201_create_shared_q")

	// 再执行一次：什么都不做，也不再搬
	m, logs = newMigrator(mgr, sharedMigrations(2))
	require.NoError(t, m.Up(ctx, Filter{}))
	assert.Equal(t, 2, strings.Count(logs.String(), "mmigrate up to date"), logs)
	assert.NotContains(t, logs.String(), "imported")
}

// testLegacyRollback 验证升级后又退回早先的版本、执行过迁移，再升级时：早先的记录表里多出来的记录让 Up 停下，
// 迁移不会再执行一遍，Status 也看得出来；把记录补进 mmigrate_applied 后照常执行。
func testLegacyRollback(t *testing.T, b backend) {
	ctx := testContext(t)
	mgr := sharedDatabase(t, b)
	legacy := func(version int, name string) legacyRow {
		return legacyRow{Version: version, Module: "shop", Name: name, AppliedAt: time.Now().UTC()}
	}
	a, c := legacy(1, "20261201_create_shared_a"), legacy(3, "20261203_create_shared_c")
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Exec("CREATE TABLE shared_a (id INTEGER)").Error)
		require.NoError(t, tx.Migrator().CreateTable(&legacyRow{}))
		require.NoError(t, tx.Create(&a).Error)
	})
	// 升级：搬了 000001，000002 由新版本执行，早先的表里没有它。再执行也不报错
	m, _ := newMigrator(mgr, sharedMigrations(2))
	require.NoError(t, m.Up(ctx, Filter{}))
	require.NoError(t, m.Up(ctx, Filter{}))

	// 退回早先的版本后执行了 000003，再升级
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Create(&c).Error)
	})
	const want = "000003 20261203_create_shared_c of module shop;"
	m, logs := newMigrator(mgr, sharedMigrations(3))
	err := m.Up(ctx, Filter{})
	require.ErrorIs(t, err, ErrLegacyRecords)
	assert.ErrorContains(t, err, "mmigrate: up "+b.driver+" default.default: ")
	assert.ErrorContains(t, err, want)
	assert.NotContains(t, err.Error(), "create_shared_a", "imported records are not reported")
	assert.NotContains(t, logs.String(), "mmigrate applied")
	assertTables(t, ctx, b, mgr, defaultTarget, nil, []string{"shared_c"})
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	require.Len(t, statuses, 2)
	for _, st := range statuses { // 早先的表不分组，用这个库的分组都停下
		require.ErrorIs(t, st.Mismatch, ErrLegacyRecords)
		assert.ErrorContains(t, st.Mismatch, want)
	}

	// 补上记录：000003 不再执行
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Create(&historyRow{Group: "default", Version: c.Version, Module: c.Module, Name: c.Name, AppliedAt: c.AppliedAt}).Error)
	})
	require.NoError(t, m.Up(ctx, Filter{}))
	assert.NotContains(t, logs.String(), "mmigrate applied")
	statuses, err = m.Status(ctx, Filter{Group: "default"})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 3, Latest: 3}}, statuses)

	// 退回时迁移文件也一起退了、同一个序号换成了别的迁移：序号有记录，名字不同，也停下
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		other := legacy(2, "20261209_create_other")
		require.NoError(t, tx.Create(&other).Error)
	})
	require.ErrorContains(t, m.Up(ctx, Filter{}), "000002 20261209_create_other of module shop;")
}

// testMismatch 验证执行过的迁移和现在的文件对不上时，Up 报错、一个迁移都不执行，Status 也看得出来：
// 序号换成了别的迁移、换了模块、语句改过。只改注释、空行和换行符不算。
func testMismatch(t *testing.T, b backend) {
	const (
		first    = "000001_20261210_create_notes.note._.sql"
		applied  = "CREATE TABLE notes (\n  id INTEGER -- 编号\n);\n"
		next     = "000002_20261211_create_labels.note._.sql"
		nextSQL  = "CREATE TABLE labels (id INTEGER);\n"
		replaced = "000001_20261211_create_orders.order._.sql"
	)
	ctx := testContext(t)
	mgr := singleDatabase(t, b)
	m, _ := newMigrator(mgr, mapMigrations(map[string]string{first: applied}))
	require.NoError(t, m.Up(ctx, Filter{}))

	for _, tt := range []struct {
		name  string
		files map[string]string
		want  string // 错误信息里要有的
	}{
		{"number reused", map[string]string{replaced: "CREATE TABLE orders (id INTEGER);", next: nextSQL},
			"version 000001 was applied as 20261210_create_notes of module note, but the file is now " + replaced},
		{"number reused without new migrations", map[string]string{replaced: "CREATE TABLE orders (id INTEGER);"}, "but the file is now " + replaced},
		{"module changed", map[string]string{"000001_20261210_create_notes.memo._.sql": applied, next: nextSQL}, "of module note"},
		{"statement changed", map[string]string{first: "CREATE TABLE notes (\n  id INTEGER,\n  title INTEGER\n);\n", next: nextSQL},
			first + " was changed after it was applied"},
		{"statement added", map[string]string{first: applied + "CREATE TABLE more (id INTEGER);\n"}, first + " was changed after it was applied"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			m, _ := newMigrator(mgr, mapMigrations(tt.files))
			err := m.Up(ctx, Filter{})
			require.ErrorIs(t, err, ErrMismatch)
			assert.ErrorContains(t, err, "mmigrate: up "+b.driver+" default.default: ")
			assert.ErrorContains(t, err, tt.want)
			assertTables(t, ctx, b, mgr, defaultTarget, []string{"notes"}, []string{"orders", "labels", "more"})
			assertHistory(t, ctx, b, mgr, defaultTarget, "note 20261210_create_notes")

			statuses, err := m.Status(ctx, Filter{})
			require.NoError(t, err)
			require.Len(t, statuses, 1)
			require.ErrorIs(t, statuses[0].Mismatch, ErrMismatch)
			assert.ErrorContains(t, statuses[0].Mismatch, tt.want)
			assert.Len(t, statuses[0].Pending, len(tt.files)-1)
		})
	}

	// 只改注释、空行、换行符：照常执行后面的迁移
	same := "-- 便签\r\n\r\nCREATE TABLE notes (\r\n\r\n  id INTEGER  -- 便签的编号\r\n);\r\n"
	m, _ = newMigrator(mgr, mapMigrations(map[string]string{first: same, next: nextSQL}))
	require.NoError(t, m.Up(ctx, Filter{}))
	assertHistory(t, ctx, b, mgr, defaultTarget, "note 20261210_create_notes", "note 20261211_create_labels")

	// 数据库比代码新时，文件里还有的那些照样核对
	m, _ = newMigrator(mgr, mapMigrations(map[string]string{replaced: "CREATE TABLE orders (id INTEGER);"}))
	require.ErrorIs(t, m.Up(ctx, Filter{}), ErrMismatch)

	// 早先建的记录表没有 checksum 列：Status 照样能看，也不改表；Up 加上这一列。以前的记录只核对名字，新的两样都核对
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Migrator().DropColumn(&historyRow{}, "Checksum"))
	})
	const third = "000003_20261212_create_tags.note._.sql"
	files := map[string]string{first: "CREATE TABLE notes (id INTEGER, title INTEGER);", next: nextSQL, third: "CREATE TABLE tags (id INTEGER);"}
	m, _ = newMigrator(mgr, mapMigrations(files))
	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	assert.Equal(t, []Status{{Target: defaultTarget, Driver: b.driver, Version: 2, Latest: 3, Pending: []int{3}, PendingFiles: []string{third}}}, statuses)
	require.NoError(t, m.Up(ctx, Filter{}))
	files[third] = "CREATE TABLE tags (id INTEGER, name INTEGER);"
	m, _ = newMigrator(mgr, mapMigrations(files))
	require.ErrorContains(t, m.Up(ctx, Filter{}), third+" was changed after it was applied")

	// 校验值清空后不核对内容，只核对名字
	in(t, ctx, mgr, defaultTarget, func(tx *gorm.DB) {
		require.NoError(t, tx.Model(&historyRow{}).Where(&historyRow{Group: "default", Version: 3}).UpdateColumn("checksum", nil).Error)
	})
	require.NoError(t, m.Up(ctx, Filter{}))
}
