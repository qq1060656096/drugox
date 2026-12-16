package cli

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMigrateNew(t *testing.T) {
	dir := newProject(t, "--example", "lite")
	now := time.Date(2026, 12, 21, 1, 0, 0, 0, time.FixedZone("CST", 8*3600)) // UTC 12 月 20 日

	// 不传 --driver：一个所有数据库通用的文件，接在 book 的建表迁移后面
	var out bytes.Buffer
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, migrateNewOptions{Module: "book", Name: "add_books_slug", Group: "business"}, now))
	assert.Equal(t, ""+
		"Created migration files:\n"+
		"  migrations/business/000002_20261220_add_books_slug.book._.sql\n"+
		"\n"+
		"Next steps:\n"+
		"  - write the SQL in the files, ending every statement with a semicolon\n"+
		"  - run make init (or go run -tags drugox_app_all_commands ./cmd/app migrate up) to apply the migrations\n", out.String())
	data, err := os.ReadFile(filepath.Join(dir, "migrations/business/000002_20261220_add_books_slug.book._.sql"))
	require.NoError(t, err)
	assert.Empty(t, data, "the file is empty")

	// 每个驱动一个文件，共用下一个序号；模块只是标签，不要求存在
	out.Reset()
	opts := migrateNewOptions{Module: "report", Name: "create_reports", Group: "business", Drivers: []string{"mysql", "postgres", "_"}}
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, opts, now))
	assert.Contains(t, out.String(), ""+
		"  migrations/business/000003_20261220_create_reports.report.mysql.sql\n"+
		"  migrations/business/000003_20261220_create_reports.report.postgres.sql\n"+
		"  migrations/business/000003_20261220_create_reports.report._.sql\n")

	// 新分组从 000001 开始
	out.Reset()
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, migrateNewOptions{Module: "audit", Name: "create_audit_logs", Group: "audit"}, now))
	assert.FileExists(t, filepath.Join(dir, "migrations/audit/000001_20261220_create_audit_logs.audit._.sql"))
}

func TestMigrateNewEmbedHint(t *testing.T) {
	// 没有 migrations/embed.go 时提示加上并传给 app.Options
	dir := newProject(t)
	var out bytes.Buffer
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, migrateNewOptions{Module: "greeting", Name: "create_greetings", Group: "business"}, time.Now()))
	assert.NotContains(t, out.String(), "embed the migrations", "generated projects embed them")
	require.NoError(t, os.Remove(filepath.Join(dir, "migrations/embed.go")))
	out.Reset()
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, migrateNewOptions{Module: "greeting", Name: "add_index", Group: "business"}, time.Now()))
	assert.Contains(t, out.String(), "  - add migrations/embed.go to embed the migrations (//go:embed *) and pass its FS as Migrations in app.Options in cmd/app/main.go\n")
}

func TestMigrateNewCommand(t *testing.T) {
	t.Chdir(newProject(t, "--example", "lite"))
	out, err := run(t, "v0.1.0", "migrate", "new", "book", "add_books_slug", "--driver", "mysql,postgres")
	require.NoError(t, err)
	assert.Contains(t, out, "add_books_slug.book.mysql.sql\n")
	matches, err := filepath.Glob(filepath.Join("migrations", "business", "000002_*_add_books_slug.book.*.sql"))
	require.NoError(t, err)
	assert.Len(t, matches, 2)

	_, err = run(t, "v0.1.0", "migrate", "new", "book")
	require.ErrorContains(t, err, "takes 2 arguments, got 1")

	// 不带子命令时打印帮助
	out, err = run(t, "v0.1.0", "migrate")
	require.NoError(t, err)
	assert.Contains(t, out, "Manage the database migrations of the current project")
}

func TestMigrateNewDefaultGroup(t *testing.T) {
	dir := newProject(t, "--example", "saas")
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	create := func(module string) string {
		var out bytes.Buffer
		require.NoError(t, runMigrateNew(t.Context(), &out, dir, migrateNewOptions{Module: module, Name: "change_" + module}, now))
		return out.String()
	}
	// 有租户库时示例模块的迁移在 tenant，接在它后面；没有迁移的模块默认在 business
	assert.Contains(t, create("book"), "  migrations/tenant/000004_20261220_change_book.book._.sql\n")
	assert.Contains(t, create("report"), "  migrations/business/000001_20261220_change_report.report._.sql\n")
	assert.Contains(t, create("report"), "  migrations/business/000002_20261220_change_report.report._.sql\n")
}

func TestMigrateNewErrors(t *testing.T) {
	dir := newProject(t)
	valid := migrateNewOptions{Module: "greeting", Name: "create_greetings", Group: "business"}
	with := func(f func(*migrateNewOptions)) migrateNewOptions {
		o := valid
		f(&o)
		return o
	}
	tests := []struct {
		name    string
		root    string
		opts    migrateNewOptions
		wantErr string
	}{
		{name: "module starts with a digit", root: dir, opts: with(func(o *migrateNewOptions) { o.Module = "1greeting" }), wantErr: `invalid module "1greeting"`},
		{name: "module too long", root: dir, opts: with(func(o *migrateNewOptions) { o.Module = "m" + strings.Repeat("x", 64) }), wantErr: "invalid module"},
		{name: "upper case name", root: dir, opts: with(func(o *migrateNewOptions) { o.Name = "AddSlug" }), wantErr: `invalid migration name "AddSlug"`},
		{name: "name with dot", root: dir, opts: with(func(o *migrateNewOptions) { o.Name = "add.slug" }), wantErr: "invalid migration name"},
		{name: "group with slash", root: dir, opts: with(func(o *migrateNewOptions) { o.Group = "../x" }), wantErr: `invalid --group "../x"`},
		{name: "driver with dash", root: dir, opts: with(func(o *migrateNewOptions) { o.Drivers = []string{"my-sql"} }), wantErr: `invalid --driver "my-sql"`},
		{name: "duplicate driver", root: dir, opts: with(func(o *migrateNewOptions) { o.Drivers = []string{"mysql", "mysql"} }), wantErr: `duplicate --driver "mysql"`},
		{name: "no go.mod", root: t.TempDir(), opts: valid, wantErr: "go.mod not found"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := runMigrateNew(t.Context(), &out, tt.root, tt.opts, time.Now())
			require.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, out.String())
			assert.NoDirExists(t, filepath.Join(tt.root, "migrations", "business"), "nothing is created")
		})
	}

	t.Run("migrations is a file", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/demo\n"), 0o644))
		require.NoError(t, os.WriteFile(filepath.Join(root, "migrations"), nil, 0o644))
		err := runMigrateNew(t.Context(), &bytes.Buffer{}, root, valid, time.Now())
		var pe *fs.PathError
		require.ErrorAs(t, err, &pe)
	})
}

// TestMigrateNewDryRun 检查 --dry-run 只打印会建的文件名，不建文件。
func TestMigrateNewDryRun(t *testing.T) {
	dir := newProject(t, "--example", "lite")
	now := time.Date(2026, 12, 20, 1, 0, 0, 0, time.UTC)
	var out bytes.Buffer
	opts := migrateNewOptions{Module: "book", Name: "add_books_slug", Group: "business", DryRun: true}
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, opts, now))
	assert.Equal(t, "Would create migration files:\n  migrations/business/000002_20261220_add_books_slug.book._.sql\n", out.String())
	assert.Len(t, migrationFiles(t, dir, "business"), 1, "no file is created")

	opts.Group = "audit"
	require.NoError(t, runMigrateNew(t.Context(), &out, dir, opts, now))
	assert.NoDirExists(t, filepath.Join(dir, "migrations/audit"), "no directory is created")
}
