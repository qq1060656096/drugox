package cli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStackValidate(t *testing.T) {
	for _, db := range []string{"sqlite", "mysql", "postgres", "sqlserver", "oracle"} {
		require.NoError(t, stack{DB: db, Cache: "redis", Queue: "kafka"}.validate(t.Context()), db)
	}
	err := stack{DB: "mariadb", Cache: "memcached", Queue: "none"}.validate(t.Context())
	require.Error(t, err)
	assert.ErrorContains(t, err, `invalid --db "mariadb", available: sqlite, mysql, postgres, sqlserver, oracle`)
	assert.ErrorContains(t, err, `invalid --cache "memcached", available: none, memory, redis`)
	assert.NotContains(t, err.Error(), "--queue")
}

func TestStackTagsAndServices(t *testing.T) {
	s := stack{DB: "sqlite", Cache: "memory", Queue: "database"}
	assert.Equal(t, map[string]bool{"drugox_mysql": false, "drugox_postgres": false, "drugox_sqlserver": false, "drugox_oracle": false}, s.tags())
	assert.Empty(t, s.services(), "nothing to start")
	assert.Empty(t, s.testDSNEnv(), "SQLite tests use temporary files")
	assert.False(t, s.tenantSchemas())

	s = stack{DB: "mysql", TenantDBs: true, Cache: "redis", Queue: "kafka"}
	assert.Equal(t, map[string]bool{"drugox_mysql": true, "drugox_postgres": false, "drugox_sqlserver": false, "drugox_oracle": false}, s.tags())
	assert.Equal(t, []string{"MySQL", "Redis", "Kafka"}, s.services())

	for _, c := range []struct {
		db, tag, service, env string
		schemas               bool
	}{
		{"mysql", "drugox_mysql", "MySQL", "BIZDB_TEST_MYSQL_DSN", false},
		{"postgres", "drugox_postgres", "PostgreSQL", "BIZDB_TEST_POSTGRES_DSN", true},
		{"sqlserver", "drugox_sqlserver", "SQL Server", "BIZDB_TEST_SQLSERVER_DSN", false},
		{"oracle", "drugox_oracle", "Oracle", "BIZDB_TEST_ORACLE_DSN", true},
	} {
		s := stack{DB: c.db, Cache: "none", Queue: "none"}
		on := 0
		for tag, v := range s.tags() {
			if v {
				on++
				assert.Equal(t, c.tag, tag, c.db)
			}
		}
		assert.Equal(t, 1, on, "%s: exactly one database tag", c.db)
		assert.Equal(t, []string{c.service}, s.services(), c.db)
		assert.Equal(t, c.env, s.testDSNEnv(), c.db)
		assert.Equal(t, c.schemas, s.tenantSchemas(), c.db)
	}
}

func TestReadStack(t *testing.T) {
	root := t.TempDir()
	_, err := readStack(t.Context(), root)
	require.ErrorIs(t, err, errNoProjectFile)
	assert.ErrorContains(t, err, ".drugox.yaml not found in the project root")

	want := stack{DB: "mysql", TenantDBs: true, Cache: "redis", Queue: "kafka", Example: "saas"}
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

	write("tenant_dbs: true\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, `.drugox.yaml: invalid db "", available: sqlite, mysql`)
	write("db: [\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, ".drugox.yaml: ")
	write("db: sqlite\ntenant_dbs: maybe\n")
	_, err = readStack(t.Context(), root)
	assert.ErrorContains(t, err, ".drugox.yaml: ")
}
