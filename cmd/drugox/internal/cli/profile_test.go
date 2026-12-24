package cli

import (
	"fmt"
	"io/fs"
	"slices"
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
		assert.Contains(t, queueChoices, p.Queue, p.Name)
		assert.Equal(t, p.NeedsQueue, p.Queue != "none", "%s: a queue is chosen exactly when it is needed", p.Name)
		// 没有数据库的 profile 没有迁移目录，也不选队列；别的 profile 都有迁移目录
		_, err = fs.Stat(templates.Profile(p.Name), templates.MigrationsDir)
		if p.NoStack {
			require.ErrorIs(t, err, fs.ErrNotExist, "%s has no database, so no migrations", p.Name)
			assert.Equal(t, "none", p.Queue, p.Name)
			assert.Contains(t, p.defaults(t.Context()), "takes no --db, --cache or --queue", p.Name)
		} else {
			require.NoError(t, err, p.Name)
		}
		assert.NotEqual(t, p.Name, p.title(t.Context()), p.Name)
		assert.NotEmpty(t, p.covers(t.Context()), p.Name)
		assert.Equal(t, p.Name == "saas", p.NeedsEnv, "%s: only saas has a required environment variable with every database", p.Name)
		// NoHTTP 的项目没有 serve 命令，别的都有
		main, err := fs.ReadFile(templates.Profile(p.Name), templates.MainFile)
		require.NoError(t, err, p.Name)
		commands, filtered := readBuiltinCommands(main)
		assert.Equal(t, p.NoHTTP, filtered && !slices.Contains(commands, "serve"), "%s: NoHTTP says whether the project has no serve command", p.Name)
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
	assert.ErrorContains(t, err, `unknown profile "nope", available: empty, hello, lite, queue, standard, standard-queue, tenant-db, saas, wecom-bot`)
	assert.Len(t, profiles, 9)
	hello, err := findProfile(t.Context(), "hello")
	require.NoError(t, err)
	assert.True(t, hello.NoStack, "hello has no database, cache or queue")
	bot, err := findProfile(t.Context(), "wecom-bot")
	require.NoError(t, err)
	assert.True(t, bot.NoStack, "wecom-bot has no database, cache or queue")
	assert.True(t, bot.NoHTTP, "wecom-bot has no HTTP server")
}

func TestProfileCommand(t *testing.T) {
	for _, args := range [][]string{{"profile"}, {"profile", "list"}} {
		out, err := run(t, "v0.1.0", args...)
		require.NoError(t, err)
		assert.Contains(t, out, "Profiles (drugox new <dir> --profile <name>; the default is empty):\n")
		assert.Contains(t, out, "  empty           An empty project: no business modules\n                  add your modules with go tool drugox module new\n                  no modules\n")
		assert.Contains(t, out, "  hello           The smallest project: one endpoint that greets in the language of the request\n"+
			"                  HTTP, configuration, logging and translations, without a database\n"+
			"                  modules: hello; takes no --db, --cache or --queue\n")
		assert.Contains(t, out, "  lite            Basics: book management\n                  HTTP, CLI, CRUD and input validation\n                  modules: book\n")
		for _, p := range profiles {
			assert.Contains(t, out, fmt.Sprintf("\n  %-15s %s\n", p.Name, p.title(t.Context())), "all nine profiles are listed")
		}
		assert.Contains(t, out, "modules: book, bookimport; --queue database (a queue is required)")
		assert.Contains(t, out, "  standard-queue  Reliable events: book management, lending and availability notices\n")
		assert.Contains(t, out, "modules: book, lending, notice; --queue database (a queue is required)")
		assert.Contains(t, out, "  saas            SaaS starter: tenant sign-up, login and goods\n"+
			"                  a shared database plus several business databases, sign-up, tokens and tenant isolation\n"+
			"                  modules: verification, account, tenants, oauth, goods\n")
		assert.Contains(t, out, "  wecom-bot       WeCom bot: answers questions with an agent CLI on this machine\n"+
			"                  a WebSocket connection to WeCom, running a CLI, streaming replies; no HTTP and no database\n"+
			"                  modules: bot; takes no --db, --cache or --queue\n")
	}
	_, err := run(t, "v0.1.0", "profile", "list", "extra")
	require.Error(t, err)

	out, err := run(t, "v0.1.0", "new", "--help")
	require.NoError(t, err)
	assert.Contains(t, out, "Profiles (drugox new <dir> --profile <name>; the default is empty):", "new --help lists the profiles")
}

func TestResolveStack(t *testing.T) {
	tests := []struct {
		name    string
		opts    newOptions
		profile string
		want    stack
		wantErr string
		target  error // 不为 nil 时错误要包装它
	}{
		{name: "defaults", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "empty"}},
		{name: "flags", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"}, want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Profile: "empty"}},
		{name: "invalid flag", opts: newOptions{Queue: "rabbitmq"}, wantErr: `invalid --queue "rabbitmq"`},
		{name: "lite", profile: "lite", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "lite"}},
		{name: "queue", profile: "queue", want: stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "queue"}},
		{name: "standard", profile: "standard", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "standard"}},
		{name: "standard-queue", profile: "standard-queue", want: stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "standard-queue"}},
		{name: "flags win over the profile", profile: "standard-queue", opts: newOptions{DB: "mysql", Cache: "redis", Queue: "kafka"},
			want: stack{DB: "mysql", Cache: "redis", Queue: "kafka", Profile: "standard-queue"}},
		{name: "a profile without a queue may get one", profile: "standard", opts: newOptions{Queue: "database"},
			want: stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "standard"}},
		{name: "tenant-db is per tenant", profile: "tenant-db", want: stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "tenant-db"}},
		{name: "tenant-db with flags", profile: "tenant-db", opts: newOptions{DB: "postgres", Queue: "kafka"},
			want: stack{DB: "postgres", Cache: "none", Queue: "kafka", Profile: "tenant-db"}},
		{name: "saas needs no services", profile: "saas", want: stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "saas"}},
		{name: "queue without a queue", profile: "queue", opts: newOptions{Queue: "none"}, wantErr: `profile "queue" needs a message queue; use --queue database or --queue kafka`},
		{name: "hello has no capabilities", profile: "hello", want: stack{DB: "none", Cache: "none", Queue: "none", Profile: "hello"}},
		{name: "hello with a database", profile: "hello", opts: newOptions{DB: "sqlite"}, target: errNoStack,
			wantErr: `profile "hello" has no database, cache or message queue, so it cannot be used with --db; to use them, start from --profile empty`},
		{name: "hello with a cache", profile: "hello", opts: newOptions{Cache: "none"}, target: errNoStack, wantErr: "so it cannot be used with --cache; "},
		{name: "hello with a queue", profile: "hello", opts: newOptions{Queue: "database"}, target: errNoStack, wantErr: "so it cannot be used with --queue; "},
		{name: "wecom-bot has no capabilities", profile: "wecom-bot", want: stack{DB: "none", Cache: "none", Queue: "none", Profile: "wecom-bot"}},
		{name: "wecom-bot with a database", profile: "wecom-bot", opts: newOptions{DB: "sqlite"}, target: errNoStack,
			wantErr: `profile "wecom-bot" has no database, cache or message queue, so it cannot be used with --db; to use them, start from --profile empty`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, err := findProfile(t.Context(), tt.profile)
			require.NoError(t, err)
			got, err := resolveStack(t.Context(), tt.opts, p)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				if tt.target != nil {
					assert.ErrorIs(t, err, tt.target)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
