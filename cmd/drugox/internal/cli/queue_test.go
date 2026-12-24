package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// queueAdd 用 drugox 版本 v0.1.0 在项目根目录 dir 里执行 queue add，返回输出。
func queueAdd(t *testing.T, dir string, opts queueAddOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runQueueAdd(t.Context(), &out, dir, opts, "v0.1.0", time.Now())
	return out.String(), err
}

// projectFiles 返回项目 dir 里所有文件的内容：相对路径 → 内容。
func projectFiles(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, name := range listFiles(t, dir) {
		files[name] = readText(t, dir, name)
	}
	return files
}

// TestQueueAdd 检查没改过的项目加了队列之后，和生成时就带队列的项目一字不差。
func TestQueueAdd(t *testing.T) {
	for _, profile := range []string{"empty", "lite", "standard"} {
		for _, db := range []string{"sqlite", "mysql"} {
			for _, kind := range []string{"database", "kafka"} {
				t.Run(profile+"/"+db+"/"+kind, func(t *testing.T) {
					dir := newProject(t, "--profile", profile, "--db", db)
					out, err := queueAdd(t, dir, queueAddOptions{Kind: kind})
					require.NoError(t, err)
					want := newProject(t, "--profile", profile, "--db", db, "--queue", kind)
					assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
					assert.Contains(t, out, "Added the "+kind+" message queue to this project (.drugox.yaml now says queue: "+kind+")")
					assert.Contains(t, out, "  config/config.yaml\n")
					assert.NotContains(t, out, "by hand", "an unedited project needs no manual change")

					_, err = moduleNew(t, dir, moduleNewOptions{Name: "order", Queue: true}, "v0.1.0")
					require.NoError(t, err, "module new --with-queue works afterwards")
				})
			}
		}
	}
	t.Run("only some built-in commands", func(t *testing.T) {
		dir := newProject(t, "--commands", "serve,migrate,queue,version")
		_, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
		require.NoError(t, err)
		want := newProject(t, "--commands", "serve,migrate,queue,version", "--queue", "database")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
		assert.Contains(t, readText(t, dir, "Makefile"), "go run -tags drugox_app_all_commands ./cmd/app queue consumer run --all")
	})
	t.Run("other app name", func(t *testing.T) {
		dir := newProject(t, "--name", "shop", "--queue", "none")
		_, err := queueAdd(t, dir, queueAddOptions{Kind: "kafka"})
		require.NoError(t, err)
		want := newProject(t, "--name", "shop", "--queue", "kafka")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir), "the name comes from app.name in the configuration")
	})
}

// TestQueueAddKeepsEdits 检查改过的文件：改动做在认得出的地方，认不出的打印出来，用户的修改都留着。
func TestQueueAddKeepsEdits(t *testing.T) {
	dir := newProject(t, "--profile", "lite", "--db", "mysql")
	config := readText(t, dir, "config/config.yaml")
	config = strings.Replace(config, "max_open_conns: 20", "max_open_conns: 50", 1) + "\n# mine\nreport:\n  page_size: 50\n"
	writeText(t, dir, "config/config.yaml", config)
	makefile := strings.Replace(readText(t, dir, "Makefile"), ".PHONY: help run", ".PHONY: help seed run", 1) + "\nseed:\n\t@echo seed\n"
	writeText(t, dir, "Makefile", makefile)
	writeText(t, dir, "README.md", "# Ours\n")
	require.NoError(t, os.Remove(filepath.Join(dir, "README.en.md")))

	out, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
	require.NoError(t, err)

	got := readText(t, dir, "config/config.yaml")
	assert.Contains(t, got, "max_open_conns: 50", "the edit is kept")
	assert.Contains(t, got, "  queue:\n    default:\n      driver: mysql\n      dsn: \"${DB_QUEUE_DSN}\"", "the queue group is added to the database section")
	assert.Contains(t, got, "report:\n  page_size: 50\n\n# ", "the queue section comes after the section added by hand")
	assert.Contains(t, got, "\nqueue:\n  - name: main ")
	cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "database", lookup(lookup(cfg, "queue").([]any)[0], "connection", "driver"))
	assert.NotNil(t, lookup(cfg, "database", "queue", "default"))
	assert.Equal(t, 50, lookup(cfg, "report", "page_size"))

	got = readText(t, dir, "Makefile")
	assert.Contains(t, got, "\nconsumer:\n\tgo run ./cmd/app queue consumer run --all\n")
	assert.Contains(t, got, "\tgo run ./cmd/app queue topic create --all\n\tgo run ./cmd/app queue consumer create --all\n")
	assert.Contains(t, got, ".PHONY: help seed run", "the edited line is left alone")
	assert.Contains(t, got, "\nseed:\n\t@echo seed\n")

	assert.Equal(t, "# Ours\n", readText(t, dir, "README.md"))
	assert.NoFileExists(t, filepath.Join(dir, "README.en.md"))
	assert.Len(t, migrationFiles(t, dir, "queue"), 1)
	assert.Contains(t, readText(t, dir, ".env.example"), "DB_QUEUE_DSN=")
	assert.Contains(t, readText(t, dir, projectFile), "\nqueue: database\n")

	assert.Contains(t, out, "Makefile: 1 change could not be placed, the lines around it have been edited; make it by hand:\n"+
		"  at the beginning of the file:\n  - .PHONY: help run init")
	assert.Contains(t, out, "\n  + .PHONY: help run init migrate-status consumer ")
	assert.Contains(t, out, "README.md: 7 changes not made, the text around them has been edited\n")
	assert.Contains(t, out, "README.en.md is not in the project; skipped\n")
	assert.NotContains(t, out, "config/config.yaml:", "every change to the configuration was placed")
	assert.Contains(t, out, "  make the changes listed above by hand\n  copy the lines added to .env.example into .env\n  make init ")

	t.Run("again after an interrupted run", func(t *testing.T) {
		// 中断在改 .drugox.yaml 之前：别的都改好了，再运行一遍只补上这一处
		before := projectFiles(t, dir)
		writeText(t, dir, projectFile, strings.Replace(before[projectFile], "queue: database", "queue: none", 1))
		out, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
		require.NoError(t, err)
		assert.Equal(t, before, projectFiles(t, dir), "nothing is added twice")
		assert.Contains(t, out, "Changed files:\n  .drugox.yaml\n")
		assert.Contains(t, out, "migrations/queue already has migrations; left as it is\n")
		assert.NotContains(t, out, "Created files:")
	})
}

func TestQueueAddExistingFiles(t *testing.T) {
	t.Run("own docker-compose.yml", func(t *testing.T) {
		dir := newProject(t)
		writeText(t, dir, "docker-compose.yml", "services:\n  mine:\n    image: mine\n")
		out, err := queueAdd(t, dir, queueAddOptions{Kind: "kafka"})
		require.NoError(t, err)
		assert.Equal(t, "services:\n  mine:\n    image: mine\n", readText(t, dir, "docker-compose.yml"), "not overwritten")
		assert.Contains(t, out, "docker-compose.yml already exists with other content; add to it by hand what it lacks of the file a new project gets:\n  + ")
		assert.Contains(t, out, "\n  +   kafka:\n")
		assert.Contains(t, readText(t, dir, projectFile), "\nqueue: kafka\n", "the rest is done")
	})
	t.Run("queue section written by hand", func(t *testing.T) {
		dir := newProject(t)
		config := readText(t, dir, "config/config.yaml") + "\nqueue:\n  - name: mine\n"
		writeText(t, dir, "config/config.yaml", config)
		out, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"), "a second queue section would break the file, so it is left alone")
		assert.Contains(t, out, "config/config.yaml: 2 changes could not be placed, the lines around them have been edited; make them by hand:\n")
		assert.Contains(t, out, "\n  + queue:\n  +   - name: main ")
		assert.Contains(t, out, "  after this line:\n          max_open_conns: 1 ", "the place is the line before it in a new project")
	})
	t.Run("windows line endings", func(t *testing.T) {
		dir := newProject(t)
		makefile := strings.ReplaceAll(readText(t, dir, "Makefile"), "\n", "\r\n")
		writeText(t, dir, "Makefile", makefile)
		_, err := queueAdd(t, dir, queueAddOptions{Kind: "database"})
		require.NoError(t, err)
		want := newProject(t, "--queue", "database")
		assert.Equal(t, strings.ReplaceAll(readText(t, want, "Makefile"), "\n", "\r\n"), readText(t, dir, "Makefile"))
	})
}

func TestQueueAddDryRun(t *testing.T) {
	dir := newProject(t)
	before := projectFiles(t, dir)
	out, err := queueAdd(t, dir, queueAddOptions{Kind: "database", DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, before, projectFiles(t, dir), "nothing is changed")
	assert.Contains(t, out, "Would add the database message queue to this project\n")
	assert.Contains(t, out, "Would create files:\n  docs/agent/module-queue.md\n  migrations/queue/000001_"+today()+"_create_mqueue_tables.mqueue.sqlite.sql\n")
	assert.Contains(t, out, "Would change files:\n  AGENTS.md\n  Makefile\n")
	assert.Contains(t, out, "  .drugox.yaml\n")
	assert.NotContains(t, out, "Next steps:")
}

func TestQueueAddErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string // drugox new 的其他参数
		kind    string
		setup   func(t *testing.T, dir string)
		wantErr string
		target  error
	}{
		{name: "invalid queue", kind: "redis", wantErr: `invalid queue "redis", available: database, kafka`},
		{name: "none", kind: "none", wantErr: `invalid queue "none", available: database, kafka`},
		{name: "already has a queue", args: []string{"--queue", "kafka"}, target: errHasQueue,
			wantErr: "this project already has a message queue (.drugox.yaml says queue: kafka)"},
		{name: "no database", args: []string{"--profile", "hello"}, target: errNoDatabase,
			wantErr: "this project has no database (.drugox.yaml says db: none)"},
		{name: "no go.mod", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, "go.mod"))) },
			wantErr: "go.mod not found in the current directory"},
		{name: "no project file", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, projectFile))) },
			target: errNoProjectFile},
		{name: "other drugox version", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "go.mod", strings.ReplaceAll(readText(t, dir, "go.mod"), "v0.1.0", "v0.2.0"))
		}, target: errVersionMismatch, wantErr: "run go tool drugox queue add database in the project"},
		{name: "unknown profile", setup: func(t *testing.T, dir string) {
			writeText(t, dir, projectFile, strings.Replace(readText(t, dir, projectFile), "profile: empty", "profile: mine", 1))
		}, target: errUnknownProfile, wantErr: `.drugox.yaml: unknown profile "mine"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := newProject(t, tt.args...)
			if tt.setup != nil {
				tt.setup(t, dir)
			}
			before := projectFiles(t, dir)
			kind := tt.kind
			if kind == "" {
				kind = "database"
			}
			_, err := queueAdd(t, dir, queueAddOptions{Kind: kind})
			require.Error(t, err)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			}
			if tt.wantErr != "" {
				assert.ErrorContains(t, err, tt.wantErr)
			}
			assert.Equal(t, before, projectFiles(t, dir), "nothing is changed")
		})
	}
}

func TestQueueAddCommand(t *testing.T) {
	dir := newProject(t)
	t.Chdir(dir)
	out, err := run(t, "v0.1.0", "queue", "add", "database", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "Would add the database message queue to this project")
	out, err = run(t, "v0.1.0", "queue", "add", "database")
	require.NoError(t, err)
	assert.Contains(t, out, "Added the database message queue to this project")
	assert.Contains(t, readText(t, dir, projectFile), "\nqueue: database\n")
	_, err = run(t, "v0.1.0", "queue", "add")
	require.Error(t, err)
	_, err = run(t, "v0.1.0", "queue", "add", "database", "kafka")
	require.Error(t, err)
	out, err = run(t, "v0.1.0", "queue")
	require.NoError(t, err)
	assert.Contains(t, out, "Add a message queue to a project generated without one", "queue alone prints the help")
}
