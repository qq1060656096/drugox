package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// writeProjectFile 在新建的临时目录里写内容是 content 的 .drugox.yaml，返回目录。
func writeProjectFile(t *testing.T, content string) string {
	t.Helper()
	root := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(root, projectFile), []byte(content), 0o644))
	return root
}

func TestReadProjectInfo(t *testing.T) {
	t.Run("round trip", func(t *testing.T) {
		root := writeProjectFile(t, string(projectInfo{Profile: "standard"}.marshal()))
		info, ok, err := readProjectInfo(t.Context(), root)
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, projectInfo{Profile: "standard"}, info)
	})

	t.Run("not found", func(t *testing.T) {
		info, ok, err := readProjectInfo(t.Context(), t.TempDir())
		require.NoError(t, err)
		assert.False(t, ok)
		assert.Zero(t, info)
	})

	t.Run("unknown fields are ignored", func(t *testing.T) {
		info, ok, err := readProjectInfo(t.Context(), writeProjectFile(t, "profile: hello\ndrugox_version: v9.9.9\n"))
		require.NoError(t, err)
		assert.True(t, ok)
		assert.Equal(t, "hello", info.Profile)
	})

	t.Run("unreadable", func(t *testing.T) {
		root := t.TempDir()
		require.NoError(t, os.Mkdir(filepath.Join(root, projectFile), 0o755))
		_, _, err := readProjectInfo(t.Context(), root)
		require.Error(t, err)
	})

	tests := []struct {
		name    string
		content string
		wantErr string
	}{
		{name: "invalid yaml", content: "profile: [\n", wantErr: ".drugox.yaml: "},
		{name: "profile is not a string", content: "profile: [a, b]\n", wantErr: ".drugox.yaml: "},
		{name: "no profile", content: "# empty\n", wantErr: ".drugox.yaml has no profile"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, ok, err := readProjectInfo(t.Context(), writeProjectFile(t, tt.content))
			require.ErrorContains(t, err, tt.wantErr)
			assert.False(t, ok)
		})
	}
}

func TestModuleProfile(t *testing.T) {
	recorded := writeProjectFile(t, "profile: standard\n")
	tests := []struct {
		name    string
		root    string
		flag    string
		want    string
		wantErr string
	}{
		{name: "recorded", root: recorded, want: "standard"},
		{name: "flag matches", root: recorded, flag: "standard", want: "standard"},
		{name: "flag does not match", root: recorded, flag: "hello", wantErr: "--profile hello does not match profile standard recorded in .drugox.yaml"},
		{name: "no file, flag", root: t.TempDir(), flag: "hello", want: "hello"},
		{name: "no file, no flag", root: t.TempDir(), wantErr: ".drugox.yaml not found in the project root"},
		{name: "invalid file", root: writeProjectFile(t, "profile: [\n"), flag: "hello", wantErr: ".drugox.yaml: "},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := moduleProfile(t.Context(), tt.root, tt.flag)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
