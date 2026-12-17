package app

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"

	"github.com/spf13/cobra"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mjob"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mlog"
)

// noop 是什么都不做的任务。
func noop(context.Context) error { return nil }

func TestJobList(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.yaml") // list 不读配置，配置文件不存在也能执行
	user := Module{
		Name: "user",
		Jobs: func(*App) []mjob.Job {
			return []mjob.Job{{Name: "purge", Description: "Delete users removed 30 days ago", Run: noop}}
		},
	}
	article := Module{
		Name: "article",
		Jobs: func(*App) []mjob.Job {
			return []mjob.Job{
				{Name: "clean_drafts", Run: noop},
				{Name: "reindex", Description: "Rebuild the search index", Run: noop},
			}
		},
	}

	t.Run("jobs", func(t *testing.T) {
		out, errOut, err := execute(t, testContext(t), []Module{user, {Name: "tag"}, article}, "job", "list", "--config", missing)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"NAME                  DESCRIPTION\n"+
			"user:purge            Delete users removed 30 days ago\n"+
			"article:clean_drafts  -\n"+
			"article:reindex       Rebuild the search index\n", out)
		assert.Empty(t, errOut)
	})

	t.Run("same job name in two modules", func(t *testing.T) {
		tag := Module{Name: "tag", Jobs: func(*App) []mjob.Job { return []mjob.Job{{Name: "reindex", Run: noop}} }}
		out, _, err := execute(t, testContext(t), []Module{article, tag}, "job", "list", "--config", missing)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"NAME                  DESCRIPTION\n"+
			"article:clean_drafts  -\n"+
			"article:reindex       Rebuild the search index\n"+
			"tag:reindex           -\n", out)
	})

	t.Run("no jobs", func(t *testing.T) {
		out, errOut, err := execute(t, testContext(t), []Module{{Name: "tag"}}, "job", "list", "--config", missing)
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, "no jobs registered\n", errOut)
	})

	t.Run("arguments", func(t *testing.T) {
		_, _, err := execute(t, testContext(t), nil, "job", "list", "extra")
		assert.Error(t, err)
	})

	t.Run("write error", func(t *testing.T) {
		cmd := Command(Options{Modules: []Module{user}})
		cmd.SetArgs([]string{"job", "list", "--config", missing})
		cmd.SetOut(errWriter{})
		assert.ErrorIs(t, cmd.ExecuteContext(testContext(t)), errWrite)
	})

	t.Run("module list shows jobs", func(t *testing.T) {
		out, _, err := execute(t, testContext(t), []Module{user}, "module", "list", "--config", missing)
		require.NoError(t, err)
		assert.Equal(t, ""+
			"NAME  REQUIRES  PROVIDES  COMMANDS\n"+
			"user  -         jobs      -\n", out)
	})
}

func TestJobRun(t *testing.T) {
	cfg, env := writeConfig(t, baseConfig(t))
	rec := &recorder{}
	boom := errors.New("boom")
	article := recordedModule("article", rec, nil)
	article.Jobs = func(a *App) []mjob.Job {
		return []mjob.Job{
			{
				Name: "check",
				Run: func(ctx context.Context) error {
					rec.add("run check")
					if a.Name != "testapp" {
						return errors.New("a is not initialized")
					}
					if tr, ok := mlang.FromContext(ctx); !ok || tr != a.Lang {
						return errors.New("a.Lang is not in the job context")
					}
					if attrs := mlog.AttrsFromContext(ctx); !assert.Contains(t, attrs, slog.String("job", "article:check")) {
						return errors.New("the job field is not in the job context")
					}
					return nil
				},
			},
			{Name: "fail", Run: func(context.Context) error { rec.add("run fail"); return boom }},
		}
	}

	t.Run("success", func(t *testing.T) {
		out, _, err := execute(t, testContext(t), []Module{article}, "job", "run", "article:check", "--config", cfg, "--env-file", env)
		require.NoError(t, err)
		assert.Empty(t, out)
		assert.Equal(t, []string{"boot article", "routes article", "run check", "shutdown article"}, rec.take())
	})

	t.Run("failure", func(t *testing.T) {
		_, _, err := execute(t, testContext(t), []Module{article}, "job", "run", "article:fail", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, boom)
		assert.EqualError(t, err, "mjob: job article:fail: boom")
		assert.Equal(t, []string{"boot article", "routes article", "run fail", "shutdown article"}, rec.take(),
			"the app is shut down after a failed job")
	})

	t.Run("unknown job", func(t *testing.T) {
		for _, name := range []string{"article:nope", "check", "user:check"} {
			_, _, err := execute(t, testContext(t), []Module{article}, "job", "run", name, "--config", cfg, "--env-file", env)
			assert.EqualError(t, err, `app: unknown job "`+name+`", the job name is <module>:<job>, run job list to see the jobs`)
		}
		assert.Empty(t, rec.take(), "the app is not booted")
	})

	t.Run("boot failure", func(t *testing.T) {
		bad := recordedModule("article", rec, boom)
		bad.Jobs = article.Jobs
		_, _, err := execute(t, testContext(t), []Module{bad}, "job", "run", "article:check", "--config", cfg, "--env-file", env)
		assert.ErrorIs(t, err, boom)
		assert.Equal(t, []string{"boot article"}, rec.take(), "the job does not run")
	})

	t.Run("config not found", func(t *testing.T) {
		missing := filepath.Join(t.TempDir(), "missing.yaml")
		_, _, err := execute(t, testContext(t), []Module{article}, "job", "run", "article:check", "--config", missing, "--env-file", env)
		assert.ErrorIs(t, err, mconfig.ErrNotFound)
		assert.Empty(t, rec.take())
	})

	t.Run("arguments", func(t *testing.T) {
		_, _, err := execute(t, testContext(t), []Module{article}, "job", "run")
		assert.Error(t, err)
		_, _, err = execute(t, testContext(t), []Module{article}, "job", "run", "article:check", "article:fail")
		assert.Error(t, err)
		assert.Empty(t, rec.take())
	})
}

func TestModuleJobsPanics(t *testing.T) {
	jobs := func(js ...mjob.Job) func(*App) []mjob.Job { return func(*App) []mjob.Job { return js } }
	tests := []struct {
		name    string
		modules []Module
		want    string
	}{
		{
			name:    "invalid name",
			modules: []Module{{Name: "article", Jobs: jobs(mjob.Job{Name: "Clean", Run: noop})}},
			want:    `app: module article: mjob: invalid job: name "Clean", must match [a-z][a-z0-9_]*`,
		},
		{
			name:    "name with the module",
			modules: []Module{{Name: "article", Jobs: jobs(mjob.Job{Name: "article:clean", Run: noop})}},
			want:    `app: module article: mjob: invalid job: name "article:clean", must match [a-z][a-z0-9_]*`,
		},
		{
			name:    "no run",
			modules: []Module{{Name: "article", Jobs: jobs(mjob.Job{Name: "clean"})}},
			want:    "app: module article: mjob: invalid job: job clean has no Run",
		},
		{
			name:    "duplicate name in a module",
			modules: []Module{{Name: "article", Jobs: jobs(mjob.Job{Name: "clean", Run: noop}, mjob.Job{Name: "clean", Run: noop})}},
			want:    `app: module article: duplicate job name "clean"`,
		},
		{
			name: "module command named job",
			modules: []Module{{Name: "dup", Commands: func(context.Context, *App) []*cobra.Command {
				return []*cobra.Command{{Use: "job"}}
			}}},
			want: `app: command "job" of module dup has the name of a built-in command`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.PanicsWithValue(t, tt.want, func() { Command(Options{Modules: tt.modules}) })
		})
	}
}
