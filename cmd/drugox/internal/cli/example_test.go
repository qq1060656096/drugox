package cli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestExamples(t *testing.T) {
	seen := map[string]bool{}
	for _, e := range examples {
		assert.False(t, seen[e.Name], "duplicate example %s", e.Name)
		seen[e.Name] = true
		assert.Len(t, e.Register, len(e.Modules), e.Name)
		assert.Contains(t, cacheChoices, e.Cache, e.Name)
		assert.Contains(t, queueChoices, e.Queue, e.Name)
		assert.Equal(t, e.NeedsQueue, e.Queue != "none", "%s: a queue is chosen exactly when it is needed", e.Name)
		assert.NotEqual(t, e.Name, e.title(t.Context()), e.Name)
		assert.NotEmpty(t, e.covers(t.Context()), e.Name)
	}
	_, err := findExample(t.Context(), "standard")
	require.NoError(t, err)
	_, err = findExample(t.Context(), "nope")
	require.ErrorIs(t, err, errUnknownExample)
	assert.ErrorContains(t, err, `unknown example "nope", available: lite, queue, standard, plus, saas, legacy`)
}

func TestExampleCommand(t *testing.T) {
	for _, args := range [][]string{{"example"}, {"example", "list"}} {
		out, err := run(t, "v0.1.0", args...)
		require.NoError(t, err)
		assert.Contains(t, out, "Examples (drugox new <dir> --example <name>):\n")
		assert.Contains(t, out, "  lite      Basics: book management\n            HTTP, CLI, CRUD and input validation\n            modules: book\n")
		assert.Contains(t, out, "modules: book, bookimport; --queue database (a queue is required)")
		assert.Contains(t, out, "modules: book, lending, notice; --tenant-dbs (required); --cache memory; --queue database (a queue is required)")
		assert.Contains(t, out, "modules: legacy, loanpoints; --queue kafka (required)")
	}
	_, err := run(t, "v0.1.0", "example", "list", "extra")
	require.Error(t, err)

	out, err := run(t, "v0.1.0", "new", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Examples (drugox new <dir> --example <name>):", "new --help lists the examples")
}

func TestResolveStack(t *testing.T) {
	find := func(name string) *example {
		e, err := findExample(t.Context(), name)
		require.NoError(t, err)
		return &e
	}
	tests := []struct {
		name      string
		opts      newOptions
		tenantSet bool
		ex        string
		want      stack
		wantErr   string
	}{
		{name: "defaults", want: stack{DB: "sqlite", Cache: "none", Queue: "none"}},
		{name: "flags", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka", TenantDBs: true}, tenantSet: true,
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", TenantDBs: true}},
		{name: "invalid flag", opts: newOptions{Queue: "rabbitmq"}, wantErr: `invalid --queue "rabbitmq"`},
		{name: "lite", ex: "lite", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Example: "lite"}},
		{name: "queue", ex: "queue", want: stack{DB: "sqlite", Cache: "none", Queue: "database", Example: "queue"}},
		{name: "standard", ex: "standard", want: stack{DB: "sqlite", Cache: "memory", Queue: "none", Example: "standard"}},
		{name: "plus", ex: "plus", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Example: "plus"}},
		{name: "flags win over the example", ex: "plus", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"},
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Example: "plus"}},
		{name: "example without a queue may get one", ex: "standard", opts: newOptions{Queue: "database"},
			want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Example: "standard"}},
		{name: "saas is per tenant", ex: "saas", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", TenantDBs: true, Example: "saas"}},
		{name: "saas with --tenant-dbs", ex: "saas", opts: newOptions{TenantDBs: true}, tenantSet: true,
			want: stack{DB: "sqlite", Cache: "memory", Queue: "database", TenantDBs: true, Example: "saas"}},
		{name: "saas without tenant databases", ex: "saas", tenantSet: true, wantErr: `example "saas" needs a database per tenant; remove --tenant-dbs=false`},
		{name: "lite with --tenant-dbs", ex: "lite", opts: newOptions{TenantDBs: true}, tenantSet: true,
			wantErr: `example "lite" has no tenant databases; remove --tenant-dbs, or use --example saas`},
		{name: "lite with --tenant-dbs=false", ex: "lite", tenantSet: true, want: stack{DB: "sqlite", Cache: "none", Queue: "none", Example: "lite"}},
		{name: "queue without a queue", ex: "queue", opts: newOptions{Queue: "none"}, wantErr: `example "queue" needs a message queue; use --queue database or --queue kafka`},
		{name: "legacy", ex: "legacy", want: stack{DB: "sqlite", Cache: "none", Queue: "kafka", Example: "legacy"}},
		{name: "legacy with a database queue", ex: "legacy", opts: newOptions{Queue: "database"}, wantErr: `example "legacy" consumes an existing Kafka topic; use --queue kafka`},
		{name: "legacy without a queue", ex: "legacy", opts: newOptions{Queue: "none"}, wantErr: `example "legacy" consumes an existing Kafka topic; use --queue kafka`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var ex *example
			if tt.ex != "" {
				ex = find(tt.ex)
			}
			got, err := resolveStack(t.Context(), tt.opts, tt.tenantSet, ex)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
