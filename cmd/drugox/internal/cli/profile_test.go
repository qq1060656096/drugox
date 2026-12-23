package cli

import (
	"io/fs"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates"
)

func TestProfiles(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range profiles {
		assert.False(t, seen[p.Name], "duplicate profile %s", p.Name)
		seen[p.Name] = true
		// 列表里的模块就是 profile 目录里的模块
		var dirs []string
		entries, err := fs.ReadDir(templates.Profile(p.Name), templates.ModuleRoot)
		if len(p.Modules) > 0 {
			require.NoError(t, err, p.Name)
		}
		for _, e := range entries {
			dirs = append(dirs, e.Name())
		}
		assert.ElementsMatch(t, p.Modules, dirs, "%s: Modules lists the directories in %s", p.Name, templates.ModuleRoot)
		assert.Contains(t, cacheChoices, p.Cache, p.Name)
		assert.Contains(t, queueChoices, p.Queue, p.Name)
		assert.Equal(t, p.NeedsQueue, p.Queue != "none", "%s: a queue is chosen exactly when it is needed", p.Name)
		assert.NotEqual(t, p.Name, p.title(t.Context()), p.Name)
		assert.NotEmpty(t, p.covers(t.Context()), p.Name)
	}
	var names []string
	for _, p := range profiles {
		names = append(names, p.Name)
	}
	assert.ElementsMatch(t, templates.Profiles(), names, "every directory in templates/profiles is a profile, and the other way round")
	assert.Equal(t, defaultProfile, profiles[0].Name, "the default profile is listed first")
	assert.Empty(t, profiles[0].Modules, "the default profile is an empty project")
	_, err := findProfile(t.Context(), "standard")
	require.NoError(t, err)
	p, err := findProfile(t.Context(), "")
	require.NoError(t, err)
	assert.Equal(t, defaultProfile, p.Name, "no --profile means the default profile")
	_, err = findProfile(t.Context(), "nope")
	require.ErrorIs(t, err, errUnknownProfile)
	assert.ErrorContains(t, err, `unknown profile "nope", available: hello, lite, queue, standard, standard-queue, saas`)
}

func TestProfileCommand(t *testing.T) {
	for _, args := range [][]string{{"profile"}, {"profile", "list"}} {
		out, err := run(t, "v0.1.0", args...)
		require.NoError(t, err)
		assert.Contains(t, out, "Profiles (drugox new <dir> --profile <name>; the default is hello):\n")
		assert.Contains(t, out, "  hello           An empty project: no business modules\n                  add your modules with go tool drugox module new\n                  no modules\n")
		assert.Contains(t, out, "  lite            Basics: book management\n                  HTTP, CLI, CRUD and input validation\n                  modules: book\n")
		assert.Contains(t, out, "modules: book, bookimport; --queue database (a queue is required)")
		assert.Contains(t, out, "  standard-queue  Reliable events: book management, lending and availability notices\n")
		assert.Contains(t, out, "modules: book, lending, notice; --cache memory; --queue database (a queue is required)")
	}
	_, err := run(t, "v0.1.0", "profile", "list", "extra")
	require.Error(t, err)

	out, err := run(t, "v0.1.0", "new", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Profiles (drugox new <dir> --profile <name>; the default is hello):", "new --help lists the profiles")
}

func TestResolveStack(t *testing.T) {
	tests := []struct {
		name    string
		opts    newOptions
		profile string
		want    stack
		wantErr string
	}{
		{name: "defaults", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "hello"}},
		{name: "flags", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"}, want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Profile: "hello"}},
		{name: "invalid flag", opts: newOptions{Queue: "rabbitmq"}, wantErr: `invalid --queue "rabbitmq"`},
		{name: "lite", profile: "lite", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "lite"}},
		{name: "queue", profile: "queue", want: stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "queue"}},
		{name: "standard", profile: "standard", want: stack{DB: "sqlite", Cache: "memory", Queue: "none", Profile: "standard"}},
		{name: "standard-queue", profile: "standard-queue", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Profile: "standard-queue"}},
		{name: "flags win over the profile", profile: "standard-queue", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"},
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Profile: "standard-queue"}},
		{name: "a profile without a queue may get one", profile: "standard", opts: newOptions{Queue: "database"},
			want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Profile: "standard"}},
		{name: "saas is per tenant", profile: "saas", want: stack{DB: "sqlite", Cache: "memory", Queue: "database", Profile: "saas"}},
		{name: "saas with flags", profile: "saas", opts: newOptions{DB: "postgres", Queue: "kafka"},
			want: stack{DB: "postgres", Cache: "memory", Queue: "kafka", Profile: "saas"}},
		{name: "queue without a queue", profile: "queue", opts: newOptions{Queue: "none"}, wantErr: `profile "queue" needs a message queue; use --queue database or --queue kafka`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := findProfile(t.Context(), tt.profile)
			require.NoError(t, err)
			got, err := resolveStack(t.Context(), tt.opts, p)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
