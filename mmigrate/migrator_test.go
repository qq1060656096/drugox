package mmigrate

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"
)

// TestPlanChecks 验证还没连数据库就能发现的问题：返回错误，一个库都不动，包括前面合法的迁移。
func TestPlanChecks(t *testing.T) {
	const users = "000001_20261210_create_users.user._.sql"
	tests := []struct {
		name    string
		files   map[string]string // 除 users 之外的文件
		wantErr error
		wantMsg string
	}{
		{
			name:    "misspelled driver",
			files:   map[string]string{"000002_20261210_create_orders.order.postgresql.sql": "SELECT 1;"},
			wantErr: ErrInvalidMigration,
			wantMsg: `group default: unknown driver "postgresql" in 000002_20261210_create_orders.order.postgresql.sql`,
		},
		{
			name: "down file",
			files: map[string]string{
				"000002_20261210_create_orders.order._.sql":    "SELECT 1;",
				"000002_20261210_create_orders.order.down.sql": "SELECT 1;",
			},
			wantErr: ErrInvalidMigration,
			wantMsg: `unknown driver "down"`,
		},
		{
			// 旧格式的文件名没有模块段和驱动段
			name:    "old file name",
			files:   map[string]string{"000002_20261210_create_orders.sql": "SELECT 1;"},
			wantErr: ErrInvalidMigration,
			wantMsg: "group default: unexpected file 000002_20261210_create_orders.sql, want <6-digit number>_<YYYYMMDD>_<name>.<module>.<driver or _>.sql",
		},
		{
			name:    "old up file",
			files:   map[string]string{"000002_20261210_create_orders.up.sql": "SELECT 1;"},
			wantErr: ErrInvalidMigration,
			wantMsg: "unexpected file 000002_20261210_create_orders.up.sql",
		},
		{
			name: "unsupported driver",
			files: map[string]string{
				"000002_20261210_create_orders.order.mysql.sql":    "SELECT 1;",
				"000002_20261210_create_orders.order.postgres.sql": "SELECT 1;",
			},
			wantErr: ErrUnsupportedDriver,
			wantMsg: "mmigrate: unsupported driver: group default: version 000002 has neither .sqlite.sql nor ._.sql (target sqlite default.default)",
		},
		{
			name:    "unbalanced block",
			files:   map[string]string{"000002_20261210_create_orders.order._.sql": "SELECT 1;\n-- +mmigrate StatementBegin\nSELECT 2;\n"},
			wantErr: ErrInvalidMigration,
			wantMsg: "000002_20261210_create_orders.order._.sql: line 2: +mmigrate StatementBegin without StatementEnd",
		},
		{
			name:    "bad file name",
			files:   map[string]string{"create_orders.sql": "SELECT 1;"},
			wantErr: ErrInvalidMigration,
			wantMsg: "unexpected file create_orders.sql",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := testContext(t)
			mgr := singleDatabase(t, sqliteBackend)
			tt.files[users] = "CREATE TABLE users (id INTEGER PRIMARY KEY);"
			m, _ := newMigrator(mgr, mapMigrations(tt.files))

			err := m.Up(ctx, Filter{})
			require.ErrorIs(t, err, tt.wantErr)
			assert.ErrorContains(t, err, tt.wantMsg)
			_, err = m.Status(ctx, Filter{})
			require.ErrorIs(t, err, tt.wantErr)
			assertTables(t, ctx, sqliteBackend, mgr, defaultTarget, nil, []string{"users", historyTable})
		})
	}
}

func TestCheck(t *testing.T) {
	const users = "000001_20261210_create_users.user._.sql"
	t.Run("valid", func(t *testing.T) {
		for _, dir := range []string{"shop", "block", "broken"} {
			// broken 的 SQL 执行时才出错，拆语句没问题
			assert.NoError(t, Check(migrationsOf(t, dir)), dir)
		}
		assert.NoError(t, Check(nil), "no migrations")
	})
	tests := []struct {
		name     string
		files    map[string]string
		dialects []string
		wantMsg  string
	}{
		{
			name:    "invalid file name",
			files:   map[string]string{users: "SELECT 1;", "create_orders.sql": "SELECT 1;"},
			wantMsg: "create_orders.sql",
		},
		{
			name:    "missing version",
			files:   map[string]string{users: "SELECT 1;", "000003_20261210_create_orders.order._.sql": "SELECT 1;"},
			wantMsg: "missing version",
		},
		{
			name:    "misspelled driver",
			files:   map[string]string{users: "SELECT 1;", "000002_20261210_create_orders.order.postgresql.sql": "SELECT 1;"},
			wantMsg: `unknown driver "postgresql"`,
		},
		{
			name:    "unclosed StatementBegin",
			files:   map[string]string{users: "-- +mmigrate StatementBegin\nSELECT 1;\n"},
			wantMsg: users,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Check(mapMigrations(tt.files), tt.dialects...)
			require.ErrorIs(t, err, ErrInvalidMigration)
			assert.ErrorContains(t, err, tt.wantMsg)
		})
	}

	t.Run("custom dialect", func(t *testing.T) {
		files := mapMigrations(map[string]string{"000001_20261210_create_users.user.tidb.sql": "SELECT 1;"})
		require.ErrorIs(t, Check(files), ErrInvalidMigration)
		assert.NoError(t, Check(files, "tidb"))
	})

	t.Run("read error", func(t *testing.T) {
		files := mapMigrations(map[string]string{users: "SELECT 1;"})
		files["default/"+users].Mode = fs.ModeSymlink // 指向不存在的文件的链接，打不开
		files["default/"+users].Data = []byte("missing")
		err := Check(files)
		require.Error(t, err)
		assert.NotErrorIs(t, err, ErrInvalidMigration)
	})
}

// TestPlanFilterSkipsChecks 验证没被选中的分组不检查驱动名：一个分组写错了驱动名，不影响别的分组。
// 文件名不合法的分组照样报错：读迁移目录时就检查所有分组的文件名。
func TestPlanFilterSkipsChecks(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	fsys := mapMigrations(map[string]string{"000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);"})
	fsys["legacy/000001_20261210_create_legacy.legacy.postgresql.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;")}
	m, _ := newMigrator(mgr, fsys)

	require.ErrorIs(t, m.Up(ctx, Filter{}), ErrInvalidMigration)
	require.NoError(t, m.Up(ctx, Filter{Group: "default"}))
	assertHistory(t, ctx, sqliteBackend, mgr, defaultTarget, "user 20261210_create_users")

	fsys["legacy/create_legacy.sql"] = &fstest.MapFile{Data: []byte("SELECT 1;")}
	require.ErrorIs(t, m.Up(ctx, Filter{Group: "default"}), ErrInvalidMigration)
}

// TestPlanFilter 验证 Filter 的各个字段。
func TestPlanFilter(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	m, _ := newMigrator(mgr, migrationsOf(t, "shop"))

	tests := []struct {
		name   string
		filter Filter
		want   []Target
		err    string // 没有选中目标库时的错误
	}{
		{name: "all", filter: Filter{}, want: []Target{defaultTarget}},
		{name: "group", filter: Filter{Group: "default"}, want: []Target{defaultTarget}},
		{name: "unconfigured group", filter: Filter{Group: "business"}, err: `mmigrate: no target database matches group "business"`},
		{name: "unknown group", filter: Filter{Group: "nope"}, err: `mmigrate: no target database matches group "nope"`},
		{name: "conn", filter: Filter{Conn: "default"}, want: []Target{defaultTarget}},
		{name: "other conn", filter: Filter{Group: "default", Conn: "nope"}, err: `mmigrate: no target database matches group "default", conn "nope"`},
		// 单库目标的 Database 为空
		{name: "database", filter: Filter{Database: "tenant_1"}, err: `mmigrate: no target database matches database "tenant_1"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			statuses, err := m.Status(ctx, tt.filter)
			if tt.err != "" {
				require.ErrorIs(t, err, ErrNoTarget)
				assert.EqualError(t, err, tt.err)
				assert.ErrorIs(t, m.Up(ctx, tt.filter), ErrNoTarget)
				return
			}
			require.NoError(t, err)
			var got []Target
			for _, s := range statuses {
				got = append(got, s.Target)
			}
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestPlanFilterWithoutMigrations 验证选中了配置里的目标库、只是分组还没有迁移文件时不报错。
func TestPlanFilterWithoutMigrations(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend) // 只有 default 分组，迁移只有 business 分组的
	m, _ := newMigrator(mgr, fstest.MapFS{
		"business/000001_20261210_create_orders.order._.sql": {Data: []byte("CREATE TABLE orders (id INTEGER PRIMARY KEY);")},
	})

	statuses, err := m.Status(ctx, Filter{Group: "default"})
	require.NoError(t, err)
	assert.Empty(t, statuses)
	require.NoError(t, m.Up(ctx, Filter{Group: "default", Conn: "default"}))
	require.ErrorIs(t, m.Up(ctx, Filter{Group: "default", Conn: "nope"}), ErrNoTarget)
}

// TestUnavailable 验证没打开的连接：Status 照样列出它和其他库，Up 选中它时一个库都不动，不选它时照常执行。
func TestUnavailable(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	refused := errors.New("connection refused")
	files := mapMigrations(map[string]string{"000001_20261210_create_orders.order._.sql": "CREATE TABLE orders (id INTEGER PRIMARY KEY);"})
	files["tenant/000001_20261210_create_notes.note.dm.sql"] = &fstest.MapFile{Data: []byte("CREATE TABLE notes (id INTEGER);")}
	m := New(mgr, files, WithUnavailable("default", "archive", "sqlite", refused), WithUnavailable("tenant", "a", "dm", refused))

	statuses, err := m.Status(ctx, Filter{})
	require.NoError(t, err)
	require.Len(t, statuses, 3)
	assert.Equal(t, Target{Group: "default", Conn: "archive"}, statuses[0].Target)
	require.ErrorIs(t, statuses[0].Err, refused)
	require.EqualError(t, statuses[0].Err, "mmigrate: status sqlite default.archive: connection refused")
	assert.Equal(t, 1, statuses[0].Latest)
	assert.Empty(t, statuses[0].Pending)
	assert.Equal(t, defaultTarget, statuses[1].Target)
	require.NoError(t, statuses[1].Err)
	assert.Equal(t, []int{1}, statuses[1].Pending)
	assert.Equal(t, Target{Group: "tenant", Conn: "a"}, statuses[2].Target)

	err = m.Up(ctx, Filter{})
	require.ErrorIs(t, err, refused)
	require.EqualError(t, err, "mmigrate: up sqlite default.archive: connection refused\nmmigrate: up dm tenant.a: connection refused")
	assertTables(t, ctx, sqliteBackend, mgr, defaultTarget, nil, []string{"orders", historyTable})
	require.ErrorIs(t, m.Up(ctx, Filter{Group: "tenant"}), refused)
	require.ErrorIs(t, m.Up(ctx, Filter{Conn: "nope"}), ErrNoTarget)

	require.NoError(t, m.Up(ctx, Filter{Conn: "default"}))
	assertHistory(t, ctx, sqliteBackend, mgr, defaultTarget, "order 20261210_create_orders")
}

// TestUpLogs 验证每执行完一个迁移记一条 info 日志，带上文件名里的模块。
func TestUpLogs(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	m, logs := newMigrator(mgr, migrationsOf(t, "shop"))

	require.NoError(t, m.Up(ctx, Filter{Group: "default"}))
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.Len(t, lines, 4)
	assert.Contains(t, lines[0], `level=INFO msg="mmigrate applied" group=default conn=default database="" version=1 module=user file=000001_20261210_create_users.user.sqlite.sql duration=`)
	assert.Contains(t, lines[3], `level=INFO msg="mmigrate applied" group=default conn=default database="" version=4 module=order file=000004_20261213_add_order_settings_note.order._.sql duration=`)

	// 再执行一次：没有要执行的迁移，记一条已是最新
	logs.Reset()
	require.NoError(t, m.Up(ctx, Filter{Group: "default"}))
	assert.Equal(t, `level=INFO msg="mmigrate up to date" group=default conn=default database="" version=4`,
		strings.TrimSpace(logs.String()[strings.Index(logs.String(), "level="):]))
}

// TestUpCanceled 验证 ctx 取消时不再执行迁移。
func TestUpCanceled(t *testing.T) {
	mgr := singleDatabase(t, sqliteBackend)
	m, _ := newMigrator(mgr, migrationsOf(t, "shop"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	err := m.Up(ctx, Filter{})
	require.ErrorIs(t, err, context.Canceled)
	assertTables(t, testContext(t), sqliteBackend, mgr, defaultTarget, nil, []string{"users"})
}

// TestUpCanceledDuringMigration 验证迁移执行到一半时 ctx 取消：这个迁移剩下的语句和记录照常执行完，在下一个迁移之前停下。
func TestUpCanceledDuringMigration(t *testing.T) {
	for _, directive := range []string{"", "-- +mmigrate NoTransaction\n"} {
		t.Run(fmt.Sprintf("no transaction %t", directive != ""), func(t *testing.T) {
			mgr := singleDatabase(t, sqliteBackend)
			m, logs := newMigrator(mgr, mapMigrations(map[string]string{
				"000001_20261210_create_users.user._.sql":   directive + "CREATE TABLE users (id INTEGER);\nCREATE TABLE user_logs (id INTEGER);\n",
				"000002_20261211_create_orders.order._.sql": "CREATE TABLE orders (id INTEGER);\n",
			}))
			ctx, cancel := context.WithCancel(testContext(t))
			defer cancel()
			require.NoError(t, mgr.MustDefault().DB().Callback().Raw().Before("gorm:raw").Register("test:cancel", func(tx *gorm.DB) {
				if strings.HasPrefix(tx.Statement.SQL.String(), "CREATE TABLE users") {
					cancel()
				}
			}))

			require.ErrorIs(t, m.Up(ctx, Filter{}), context.Canceled)
			ctx = testContext(t)
			assertTables(t, ctx, sqliteBackend, mgr, defaultTarget, []string{"users", "user_logs"}, []string{"orders"})
			assertHistory(t, ctx, sqliteBackend, mgr, defaultTarget, "user 20261210_create_users")
			assert.Equal(t, 1, strings.Count(logs.String(), `msg="mmigrate applied"`))
			assert.Contains(t, logs.String(), `level=WARN msg="mmigrate stopping: waiting for the running migration" group=default conn=default database="" version=1 file=000001_`)
		})
	}
}

// TestNoTransaction 验证 NoTransaction：能用事务的数据库上也不把文件放进事务，失败时前面的语句已经生效。
func TestNoTransaction(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	m, _ := newMigrator(mgr, mapMigrations(map[string]string{
		"000001_20261210_create_orders.order._.sql": "-- +mmigrate NoTransaction\nCREATE TABLE orders (id INTEGER PRIMARY KEY);\nCREATE TABLE broken (id INTEGER PRIMARY KEY;\n",
	}))

	require.ErrorContains(t, m.Up(ctx, Filter{}), "statement 2: ")
	assertTables(t, ctx, sqliteBackend, mgr, defaultTarget, []string{"orders"}, []string{"broken"})
	assertHistory(t, ctx, sqliteBackend, mgr, defaultTarget)
}

// TestNoMigrations 验证迁移目录为 nil 或者没有分组时什么都不做；目录读不了时返回错误。
func TestNoMigrations(t *testing.T) {
	ctx := testContext(t)
	mgr := singleDatabase(t, sqliteBackend)
	for name, fsys := range map[string]fs.FS{"nil": nil, "no groups": fstest.MapFS{"embed.go": {Data: []byte("package migrations\n")}}} {
		t.Run(name, func(t *testing.T) {
			m, _ := newMigrator(mgr, fsys)
			require.NoError(t, m.Up(ctx, Filter{}))
			statuses, err := m.Status(ctx, Filter{})
			require.NoError(t, err)
			assert.Empty(t, statuses)
			assertTables(t, ctx, sqliteBackend, mgr, defaultTarget, nil, []string{historyTable})
		})
	}

	m, _ := newMigrator(mgr, os.DirFS("testdata/missing"))
	err := m.Up(ctx, Filter{})
	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.ErrorContains(t, err, "mmigrate: read migrations: ")
}

// TestNewDefaults 验证没有设置 logger 时用 slog.Default()。
func TestNewDefaults(t *testing.T) {
	mgr := openManager(t, mdb.Config{"default": {"default": {Driver: "sqlite", DSN: ":memory:"}}})
	assert.Same(t, slog.Default(), New(mgr, nil).logger)
	assert.Same(t, slog.Default(), New(mgr, nil, WithLogger(nil)).logger)
}

func TestSharedTargets(t *testing.T) {
	db := singleDatabase(t, sqliteBackend)
	names := []string{"shop_b", "shop_a", "shop_a", ""}
	option := WithDatabases("default", "default", names...)
	names[0] = "ignored"
	m := New(db, nil, option)
	targets, err := m.targets("default")
	require.NoError(t, err)
	assert.Equal(t, []Target{{Group: "default", Conn: "default", Database: "shop_a"}, {Group: "default", Conn: "default", Database: "shop_b"}}, targets)
	targets, err = New(db, nil, WithDatabases("default", "default")).targets("default")
	require.NoError(t, err)
	assert.Empty(t, targets, "an empty allowlist must not migrate the pool's own database")
}
