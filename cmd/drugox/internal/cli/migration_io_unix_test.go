//go:build unix

package cli

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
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

func TestRelSlashKeepsIncompatiblePath(t *testing.T) {
	require.Equal(t, "relative/path", relSlash(t.TempDir(), "relative/path"))
}
