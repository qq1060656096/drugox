package app

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
)

// migrations 返回迁移目录：files 是 <分组>/<文件名> → SQL。
func migrations(files map[string]string) fstest.MapFS {
	fsys := fstest.MapFS{}
	for path, sql := range files {
		fsys[path] = &fstest.MapFile{Data: []byte(sql)}
	}
	return fsys
}

// TestMigrateLogStream 检查 migrate 的控制台日志写到标准错误，配的是 stdout 也一样。
func TestMigrateLogStream(t *testing.T) {
	cfg, env := writeConfig(t, "app: {name: shop}\nlog:\n  outputs:\n    - {driver: console, stream: stdout}\n"+sqliteDatabase(t))
	opts := Options{ConfigFile: cfg, EnvFile: env, LookupEnv: noEnv,
		Migrations: migrations(map[string]string{"local/000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);"})}
	stdout, stderr := captureStd(t, func() {
		_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
		assert.NoError(t, err)
	})
	assert.Empty(t, stdout)
	assert.Contains(t, stderr, "mmigrate applied")
}

func TestMigrate(t *testing.T) {
	// sqliteDatabase 的分组是 local，迁移放在 local 目录下；配置里没有的 business 分组跳过
	files := map[string]string{
		"local/000001_20261210_create_users.user._.sql":        "CREATE TABLE users (id INTEGER PRIMARY KEY);",
		"local/000002_20261211_create_articles.article._.sql":  "CREATE TABLE articles (id INTEGER PRIMARY KEY);",
		"business/000001_20261210_create_tenants.tenant._.sql": "CREATE TABLE tenants (id INTEGER PRIMARY KEY);",
	}
	cfg, _ := writeConfig(t, baseConfig(t)+sqliteDatabase(t))
	modules := []Module{{Name: "user"}, {Name: "article"}}
	run := func(t *testing.T, fsys fstest.MapFS, args ...string) (string, string, error) {
		t.Helper()
		// 配置文件用 Options.ConfigFile 传入：它是 --config 的默认值
		opts := Options{Modules: modules, Migrations: fsys, ConfigFile: cfg}
		return executeOptions(t, testContext(t), opts, append([]string{"migrate"}, args...)...)
	}

	// --dry-run 按执行顺序列出要执行的文件，什么都不执行
	all := migrations(files)
	out, errOut, err := run(t, all, "up", "--dry-run")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"would apply 2 migrations on local.default:\n"+
		"  000001_20261210_create_users.user._.sql\n"+
		"  000002_20261211_create_articles.article._.sql\n", out)
	assert.Empty(t, errOut)

	// 先只有第一个迁移
	first := migrations(map[string]string{"local/000001_20261210_create_users.user._.sql": files["local/000001_20261210_create_users.user._.sql"]})
	out, errOut, err = run(t, first, "status")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  -        000001  000001\n", out, "the dry run applied nothing")
	assert.Empty(t, errOut)

	_, _, err = run(t, first, "up")
	require.NoError(t, err)
	out, _, err = run(t, first, "status")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  000001   000001  -\n", out)

	// 加了 article 的迁移，接在同一条序号线后面；执行全部，再执行一次没有变化
	out, _, err = run(t, all, "status")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  000001   000002  000002\n", out)
	out, _, err = run(t, all, "up", "--dry-run")
	require.NoError(t, err)
	assert.Equal(t, "would apply 1 migration on local.default:\n  000002_20261211_create_articles.article._.sql\n", out)
	for range 2 {
		_, _, err = run(t, all, "up")
		require.NoError(t, err)
	}
	out, _, err = run(t, all, "status", "--group", "local")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  000002   000002  -\n", out)
	// 没有要执行的迁移时和真的执行一样什么都不打印
	out, errOut, err = run(t, all, "up", "--dry-run")
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Empty(t, errOut)

	// 数据库比代码新（滚动发布时的旧实例）
	out, _, err = run(t, first, "status")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  000002   000001  ahead of files\n", out)
	out, errOut, err = run(t, first, "up", "--dry-run")
	require.NoError(t, err)
	assert.Empty(t, out)
	assert.Equal(t, "would skip local.default: the database is ahead of the files (version 000002, latest 000001)\n", errOut)

	// 执行过的迁移和文件对不上：status 看得出来，up 和它的 --dry-run 都报错
	replaced := migrations(map[string]string{
		"local/000001_20261212_create_orders.order._.sql": "CREATE TABLE orders (id INTEGER PRIMARY KEY);",
	})
	const mismatch = "sqlite local.default: mmigrate: applied migration does not match its file: version 000001 was applied as " +
		"20261210_create_users of module user, but the file is now 000001_20261212_create_orders.order._.sql; " +
		"restore the applied file and give the new migration the next number"
	out, errOut, err = run(t, replaced, "status")
	require.NoError(t, err)
	assert.Equal(t, ""+
		"TARGET         DRIVER  VERSION  LATEST  PENDING\n"+
		"local.default  sqlite  000002   000001  mismatch\n", out)
	assert.Equal(t, "mmigrate: "+mismatch+"\n", errOut)
	out, _, err = run(t, replaced, "up", "--dry-run")
	require.EqualError(t, err, "mmigrate: "+mismatch)
	assert.Empty(t, out)
	_, _, err = run(t, replaced, "up")
	require.EqualError(t, err, "mmigrate: up "+mismatch)

	// 过滤后没有目标库：报错，部署脚本不会以为执行成功了
	for _, args := range [][]string{{"status"}, {"up"}, {"up", "--dry-run"}} {
		out, _, err = run(t, all, append(args, "--group", "missing")...)
		require.ErrorIs(t, err, mmigrate.ErrNoTarget, args)
		assert.EqualError(t, err, `mmigrate: no target database matches group "missing"`, args)
		assert.Empty(t, out, args)
	}
	_, _, err = run(t, all, "status", "--database", "tenant_1")
	require.ErrorIs(t, err, mmigrate.ErrNoTarget)
}

func TestMigrateErrors(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml")
	users := migrations(map[string]string{"local/000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);"})
	run := func(t *testing.T, fsys fstest.MapFS, args ...string) (string, string, error) {
		t.Helper()
		opts := Options{Modules: []Module{{Name: "user"}}}
		if fsys != nil {
			opts.Migrations = fsys
		}
		return executeOptions(t, testContext(t), opts, append([]string{"migrate"}, args...)...)
	}

	t.Run("no migrations", func(t *testing.T) {
		for _, args := range [][]string{{"status"}, {"up"}, {"up", "--dry-run"}} {
			// 没有迁移时不读配置，配置文件不存在也能执行
			out, errOut, err := run(t, nil, append(args, "--config", missing)...)
			require.NoError(t, err, args)
			assert.Empty(t, out, args)
			assert.Equal(t, "no migrations registered\n", errOut, args)
		}
	})

	t.Run("no database", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t))
		_, _, err := run(t, users, "status", "--config", cfg)
		require.EqualError(t, err, "app: migrate: the database section is not configured")
	})

	t.Run("config error", func(t *testing.T) {
		_, _, err := run(t, users, "status", "--config", missing)
		require.Error(t, err)
	})

	t.Run("invalid files touch nothing", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+sqliteDatabase(t))
		broken := migrations(map[string]string{
			"local/000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);",
			"local/create_broken.sql":                       "CREATE TABLE broken (id INTEGER PRIMARY KEY);",
		})
		for _, args := range [][]string{{"up"}, {"up", "--dry-run"}, {"status"}} {
			_, _, err := run(t, broken, append(args, "--config", cfg)...)
			require.ErrorIs(t, err, mmigrate.ErrInvalidMigration, args)
		}
		out, _, err := run(t, users, "status", "--config", cfg)
		require.NoError(t, err)
		assert.Contains(t, out, "local.default  sqlite  -        000001  000001\n", "000001 is not applied either")
	})

	t.Run("failed migration", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+sqliteDatabase(t))
		bad := migrations(map[string]string{"local/000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY;"})
		_, _, err := run(t, bad, "up", "--config", cfg)
		require.ErrorContains(t, err, "mmigrate: up sqlite local.default version 000001 (000001_20261210_create_users.user._.sql): statement 1: ")
	})

	t.Run("write error", func(t *testing.T) {
		cfg, _ := writeConfig(t, baseConfig(t)+sqliteDatabase(t))
		cmd := Command(Options{Migrations: users})
		cmd.SetArgs([]string{"migrate", "status", "--config", cfg})
		cmd.SetOut(errWriter{})
		assert.ErrorIs(t, cmd.ExecuteContext(testContext(t)), errWrite)
	})

	t.Run("arguments", func(t *testing.T) {
		_, _, err := run(t, users, "up", "extra")
		assert.Error(t, err)
	})

	t.Run("module flag is gone", func(t *testing.T) {
		_, _, err := run(t, users, "up", "--module", "user", "--config", missing)
		require.ErrorContains(t, err, "unknown flag: --module")
	})
}

// TestWriteMigrations 验证租户库的目标写成 <分组>.<连接>.<库>（SQLite 不能切库，TestMigrate 覆盖不到）。
func TestWriteMigrations(t *testing.T) {
	var out bytes.Buffer
	require.NoError(t, writeMigrations(&out, []mmigrate.Status{
		{Target: mmigrate.Target{Group: "business", Conn: "cluster_1", Database: "tenant_2"}, Driver: "mysql", Version: 1, Latest: 3, Pending: []int{2, 3}},
	}))
	assert.Equal(t, ""+
		"TARGET                       DRIVER  VERSION  LATEST  PENDING\n"+
		"business.cluster_1.tenant_2  mysql   000001   000003  000002, 000003\n", out.String())
}

// TestPrepareMigrations 验证独立命令按过滤条件发现新连接，调用时只打开了默认连接，预览只读，准备失败时终止迁移。
func TestPrepareMigrations(t *testing.T) {
	cfg, _ := writeConfig(t, baseConfig(t)+brokenDatabase(t)) // 没选中的库坏了不影响
	target := mdb.ConnConfig{Driver: "sqlite", DSN: filepath.Join(t.TempDir(), "new.db")}
	opts := Options{ConfigFile: cfg, Migrations: migrations(map[string]string{
		"business/000001_20261228_create_goods.goods.sqlite.sql": "CREATE TABLE goods (id INTEGER PRIMARY KEY);",
	})}
	calls := 0
	opts.PrepareMigrations = func(ctx context.Context, a *App, f mmigrate.Filter) (mdb.Config, error) {
		calls++
		require.NoError(t, ctx.Err())
		require.Equal(t, mmigrate.Filter{Group: "business", Conn: "shop"}, f)
		require.Equal(t, []string{"default"}, a.DB.Groups())
		return mdb.Config{f.Group: {f.Conn: target}}, nil
	}
	run := func(args ...string) string {
		t.Helper()
		out, _, err := executeOptions(t, testContext(t), opts, append([]string{"migrate", "--group", "business", "--conn", "shop"}, args...)...)
		require.NoError(t, err)
		return out
	}
	assert.Contains(t, run("up", "--dry-run"), "would apply 1 migration")
	assert.Contains(t, run("status"), "business.shop")
	run("up")
	assert.Empty(t, run("up", "--dry-run"))
	assert.Equal(t, 4, calls)
	opts.PrepareMigrations = func(context.Context, *App, mmigrate.Filter) (mdb.Config, error) { return nil, assert.AnError }
	_, _, err := executeOptions(t, testContext(t), opts, "migrate", "up")
	require.ErrorIs(t, err, assert.AnError)

	// 默认连接打不开时不知道还有哪些库：选中别的库也报它的错误，status 仍然列出配置里的库
	missing := filepath.Join(t.TempDir(), "missing", "app.db")
	opts.ConfigFile, _ = writeConfig(t, baseConfig(t)+fmt.Sprintf("database:\n  default:\n    default: {driver: sqlite, dsn: %q}\n", missing))
	opts.PrepareMigrations = func(context.Context, *App, mmigrate.Filter) (mdb.Config, error) {
		t.Error("called without the default connection")
		return nil, nil
	}
	_, _, err = executeOptions(t, testContext(t), opts, "migrate", "status", "--group", "business")
	require.ErrorContains(t, err, "mdb: open default.default: ")
	opts.Migrations = migrations(map[string]string{"default/000001_20261228_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);"})
	out, _, err := executeOptions(t, testContext(t), opts, "migrate", "status")
	require.ErrorContains(t, err, "mmigrate: status sqlite default.default: mdb: open default.default: ")
	assert.Contains(t, out, "default.default  sqlite  -        000001  error\n")
}

// brokenDatabase 返回 database 段：default.default 是能用的 SQLite 数据库，default.archive 打不开。
func brokenDatabase(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	return fmt.Sprintf("database:\n  default:\n    default: {driver: sqlite, dsn: %q}\n    archive: {driver: sqlite, dsn: %q}\n",
		filepath.Join(dir, "app.db"), filepath.Join(dir, "missing", "archive.db"))
}

// TestMigrateUnavailable 验证一个库打不开时：status 照样列出所有库，以错误结束；up 和它的 --dry-run 什么都不执行，提示先处理其他库；
// 用 --conn 只处理其他库时照常执行。
func TestMigrateUnavailable(t *testing.T) {
	cfg, _ := writeConfig(t, baseConfig(t)+brokenDatabase(t))
	opts := Options{ConfigFile: cfg, Migrations: migrations(map[string]string{
		"default/000001_20261210_create_users.user._.sql": "CREATE TABLE users (id INTEGER PRIMARY KEY);",
	})}
	run := func(args ...string) (string, string, error) {
		t.Helper()
		return executeOptions(t, testContext(t), opts, append([]string{"migrate"}, args...)...)
	}
	status := func(pending string) {
		t.Helper()
		out, errOut, err := run("status")
		require.ErrorContains(t, err, "mmigrate: status sqlite default.archive: mdb: open default.archive: ")
		assert.Equal(t, ""+
			"TARGET           DRIVER  VERSION  LATEST  PENDING\n"+
			"default.archive  sqlite  -        000001  error\n"+
			"default.default  sqlite  "+pending+"\n", out)
		assert.Empty(t, errOut)
	}
	const hint = "\nnothing was applied; to migrate the other databases first, select them with --conn or --group"
	status("-        000001  000001")
	for _, args := range [][]string{{"up"}, {"up", "--dry-run"}} {
		out, _, err := run(args...)
		require.ErrorContains(t, err, "sqlite default.archive: mdb: open default.archive: ", args)
		assert.ErrorContains(t, err, hint, args)
		assert.Empty(t, out, args)
	}
	status("-        000001  000001")

	_, _, err := run("up", "--conn", "archive")
	require.ErrorContains(t, err, "mdb: open default.archive: ")
	assert.NotContains(t, err.Error(), hint, "there is no other database")
	_, _, err = run("up", "--conn", "default")
	require.NoError(t, err)
	status("000001   000001  -")
	out, _, err := run("status", "--conn", "default")
	require.NoError(t, err)
	assert.NotContains(t, out, "archive")
}
