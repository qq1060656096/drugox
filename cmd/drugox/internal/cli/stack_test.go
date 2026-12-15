package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStackValidate(t *testing.T) {
	require.NoError(t, stack{DB: "mysql", Cache: "redis", Queue: "kafka"}.validate(t.Context()))
	err := stack{DB: "postgres", Cache: "memcached", Queue: "none"}.validate(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, `invalid --db "postgres", available: sqlite, mysql`)
	assert.ErrorContains(t, err, `invalid --cache "memcached", available: none, memory, redis`)
	assert.NotContains(t, err.Error(), "--queue")
}

func TestStackTagsAndServices(t *testing.T) {
	s := stack{DB: "sqlite", Cache: "memory", Queue: "database"}
	assert.Equal(t, map[string]bool{"drugox_tenant": false, "drugox_mysql": false}, s.tags())
	assert.Empty(t, s.services(), "nothing to start")

	s = stack{DB: "mysql", Tenant: true, Cache: "redis", Queue: "kafka"}
	assert.Equal(t, map[string]bool{"drugox_tenant": true, "drugox_mysql": true}, s.tags())
	assert.Equal(t, []string{"MySQL", "Redis", "Kafka"}, s.services())
}

func TestReadStack(t *testing.T) {
	root := t.TempDir()
	_, err := readStack(t.Context(), root)
	require.ErrorIs(t, err, errNoProjectFile)
	assert.ErrorContains(t, err, ".drugox.yaml not found in the project root")

	want := stack{DB: "mysql", Tenant: true, Cache: "redis", Queue: "kafka", Example: "branches"}
	require.NoError(t, os.WriteFile(filepath.Join(root, projectFile), want.marshal(), 0o644))
	got, err := readStack(t.Context(), root)
	require.NoError(t, err)
	assert.Equal(t, want, got, "marshal and readStack round-trip")

	write := func(content string) {
		require.NoError(t, os.WriteFile(filepath.Join(root, projectFile), []byte(content), 0o644))
	}
	write("db: sqlite\nunknown: 1\n")
	got, err = readStack(t.Context(), root)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "sqlite", Cache: "none", Queue: "none"}, got, "cache and queue default to none")

	write("tenant: true\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, `.drugox.yaml: invalid db "", available: sqlite, mysql`)
	write("db: [\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, ".drugox.yaml: ")
	write("db: sqlite\ntenant: maybe\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, ".drugox.yaml: ")
}
