package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang/extract"
	"github.com/qq1060656096/drugox/profiles"
)

// TestGeneratedDescriptions 检查增删模板或修改说明后是否重新生成了翻译入口。
func TestGeneratedDescriptions(t *testing.T) {
	want, err := os.ReadFile(filepath.Join("..", "..", "profile_descriptions_gen.go"))
	require.NoError(t, err)
	t.Chdir(t.TempDir())
	require.NoError(t, run())
	got, err := os.ReadFile("profile_descriptions_gen.go")
	require.NoError(t, err)
	assert.Equal(t, string(want), string(got), "run go generate ./cmd/drugox/internal/cli after changing profile descriptions")
}

// TestGenerate 检查相同的说明只生成一次，特殊字符经过转义后仍能提取出原文。
func TestGenerate(t *testing.T) {
	const description = `Example with "quotes" and a backslash \`
	src, err := generate([]profiles.Profile{{Description: description}, {}, {Description: description}})
	require.NoError(t, err)
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "profile.go"), src, 0o644))
	msgs, warnings, err := extract.Scan(dir)
	require.NoError(t, err)
	assert.Empty(t, warnings)
	require.Len(t, msgs, 1)
	assert.Equal(t, description, msgs[0].ID)
	assert.Len(t, msgs[0].Positions, 1)
}
