package mmigrate

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/qq1060656096/drugox/mdb"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

type brokenCatalog struct {
	targetCatalog
	fault string
	err   error
	calls int
}

func (c *brokenCatalog) Conns(g string) ([]string, error) {
	if c.fault == "connections" {
		return nil, c.err
	}
	return c.targetCatalog.Conns(g)
}
func (c *brokenCatalog) Conn(g, n string) (*gorm.DB, error) {
	c.calls++
	if c.fault == "dialect" || (c.fault == "target connection" && c.calls == 2) {
		return nil, c.err
	}
	return c.targetCatalog.Conn(g, n)
}
func (c *brokenCatalog) Targets(g string) ([]mdb.Target, error) {
	if c.fault == "targets" {
		return nil, c.err
	}
	return c.targetCatalog.Targets(g)
}

type brokenSub struct{ fstest.MapFS }

func (b brokenSub) Sub(string) (fs.FS, error) { return nil, fs.ErrPermission }

func TestPlanningResourceFailures(t *testing.T) {
	db := singleDatabase(t, sqliteBackend)
	src := mapMigrations(map[string]string{"000001_20260101_init.app._.sql": "SELECT 1;"})
	for _, fault := range []string{"connections", "dialect", "targets", "target connection"} {
		t.Run(fault, func(t *testing.T) {
			want := errors.New("catalog unavailable")
			m := New(db, src)
			m.db = &brokenCatalog{targetCatalog: db, fault: fault, err: want}
			_, err := m.Status(t.Context(), Filter{})
			require.ErrorIs(t, err, want)
		})
	}
	_, err := loadGroups(brokenSub{src})
	require.ErrorIs(t, err, fs.ErrPermission)
	_, err = readMigrations(os.DirFS(filepath.Join(t.TempDir(), "missing")))
	require.ErrorIs(t, err, fs.ErrNotExist)
	_, err = newSteps(group{name: "default", fsys: fstest.MapFS{}, migrations: []migration{{files: map[string]string{Generic: "missing"}}}}, "sqlite")
	require.ErrorIs(t, err, fs.ErrNotExist)
}

func TestMigrationHistoryErrors(t *testing.T) {
	db := singleDatabase(t, sqliteBackend)
	conn := db.MustDefault()
	m := New(db, mapMigrations(map[string]string{"000001_20260101_init.app._.sql": "SELECT 1;"}))
	ctx := t.Context()
	tk := task{target: mdb.Target{Group: "default", Conn: "default"}, driver: "oracle"}
	require.ErrorContains(t, m.up(ctx, tk), "prepare mmigrate_applied on oracle default.default")
	tk.target.Database = "missing"
	require.Equal(t, "oracle default.default.missing", tk.String())
	require.ErrorIs(t, m.pin(ctx, tk.target, nil), mdb.ErrDatabaseNotFound)
	require.ErrorIs(t, m.pin(ctx, mdb.Target{Group: "unknown"}, nil), mdb.ErrGroupNotFound)
	require.NoError(t, conn.Exec("CREATE TABLE mmigrate_applied (other INTEGER)").Error)
	_, err := m.Status(ctx, Filter{})
	require.ErrorContains(t, err, "status sqlite default.default")
	require.ErrorContains(t, m.Up(ctx, Filter{}), "prepare mmigrate_applied on sqlite default.default")
	require.ErrorContains(t, apply(conn, false, "default", step{version: 1}), "record in mmigrate_applied")
	require.NoError(t, conn.Exec("DROP TABLE mmigrate_applied").Error)
	// 早先的记录表读不了时，Status 和 Up 都报错，不当成没执行过
	require.NoError(t, conn.Exec("CREATE TABLE mmigrate_history (other INTEGER)").Error)
	_, err = m.Status(ctx, Filter{})
	require.ErrorContains(t, err, "status sqlite default.default")
	require.ErrorContains(t, m.Up(ctx, Filter{}), "prepare mmigrate_applied on sqlite default.default")
	require.NoError(t, conn.Exec("DROP TABLE mmigrate_history").Error)
	_, err = ensureHistory(conn, "sqlite", "default")
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	require.NoError(t, conn.Callback().Query().After("gorm:query").Register("test:cancel_after_version", func(*gorm.DB) { cancel() }))
	require.ErrorIs(t, m.Up(ctx, Filter{}), context.Canceled)
}

func TestCreateFileSystemErrors(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	require.NoError(t, os.WriteFile(file, nil, 0600))
	_, err := Create(filepath.Join(file, "nested"), "app", "change", time.Now())
	require.Error(t, err)
	dir := t.TempDir()
	_, err = Create(dir, "app", "change", time.Now(), "sqlite", strings.Repeat("a", 300))
	require.Error(t, err)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries, "remove files from the failed batch")
}
