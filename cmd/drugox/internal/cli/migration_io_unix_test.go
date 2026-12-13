//go:build unix

package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMigrateWithoutWorkingDirectory(t *testing.T) {
	chdirUnsearchable(t)
	cmd := migrateNewCommand(t.Context())
	cmd.SetArgs([]string{"article", "create"})
	require.ErrorIs(t, cmd.ExecuteContext(t.Context()), fs.ErrPermission)
}

func TestMigratePreservesStatError(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "go.mod")
	require.NoError(t, os.Symlink("go.mod", p))
	err := runMigrateNew(t.Context(), io.Discard, root, migrateNewOptions{Module: "article", Name: "create", Group: "default"}, time.Now())
	var pe *fs.PathError
	require.ErrorAs(t, err, &pe)
	require.Equal(t, p, pe.Path)
	require.False(t, errors.Is(err, fs.ErrNotExist))
}

func TestCopyMigrationsRollsBackUnwritableFiles(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores file permissions")
	}
	root := t.TempDir()
	dir := filepath.Join(root, migrationsDir, "default")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	m := templateMigration{group: "default", name: "create", drivers: []string{"_"}, data: [][]byte{[]byte("SELECT 1;")}}
	withUmask(0o222, func() {
		_, err := copyMigrations(root, []templateMigration{m}, "article", strings.NewReplacer(), time.Now())
		require.ErrorIs(t, err, fs.ErrPermission)
	})
	files, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, files)
}

func TestRelSlashKeepsIncompatiblePath(t *testing.T) {
	require.Equal(t, "relative/path", relSlash(t.TempDir(), "relative/path"))
}
