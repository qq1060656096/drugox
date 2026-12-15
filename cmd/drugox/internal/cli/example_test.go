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
		assert.NotEmpty(t, e.description(t.Context()), e.Name)
	}
	_, err := findExample(t.Context(), "lending")
	require.NoError(t, err)
	_, err = findExample(t.Context(), "nope")
	require.ErrorIs(t, err, errUnknownExample)
	assert.ErrorContains(t, err, `unknown example "nope", available: catalog, import, lending, notify, branches`)
}

func TestExampleCommand(t *testing.T) {
	for _, args := range [][]string{{"example"}, {"example", "list"}} {
		out, err := run(t, "v0.1.0", args...)
		require.NoError(t, err)
		assert.Contains(t, out, "Examples (drugox new <dir> --example <name>):\n")
		assert.Contains(t, out, "  catalog   S1 Single-library catalog")
		assert.Contains(t, out, "modules: book, bookimport; --queue database (a queue is required)")
		assert.Contains(t, out, "modules: book, lending, notice; --tenant (required); --cache memory; --queue database (a queue is required)")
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
		{name: "flags", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka", Tenant: true}, tenantSet: true,
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Tenant: true}},
		{name: "invalid flag", opts: newOptions{Queue: "rabbitmq"}, wantErr: `invalid --queue "rabbitmq"`},
		{name: "example fills in", ex: "notify", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Example: "notify"}},
		{name: "flags win over the example", ex: "notify", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"},
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Example: "notify"}},
		{name: "example without a queue may get one", ex: "lending", opts: newOptions{Queue: "database"},
			want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Example: "lending"}},
		{name: "branches is per tenant", ex: "branches", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Tenant: true, Example: "branches"}},
		{name: "branches with --tenant", ex: "branches", opts: newOptions{Tenant: true}, tenantSet: true,
			want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Tenant: true, Example: "branches"}},
		{name: "branches without tenant", ex: "branches", tenantSet: true, wantErr: "example branches needs a database per tenant; remove --tenant=false"},
		{name: "catalog with --tenant", ex: "catalog", opts: newOptions{Tenant: true}, tenantSet: true,
			wantErr: "example catalog uses a single business database; remove --tenant, or use --example branches"},
		{name: "catalog with --tenant=false", ex: "catalog", tenantSet: true, want: stack{DB: "sqlite", Cache: "none", Queue: "none", Example: "catalog"}},
		{name: "import without a queue", ex: "import", opts: newOptions{Queue: "none"}, wantErr: "example import needs a message queue; use --queue database or --queue kafka"},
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
