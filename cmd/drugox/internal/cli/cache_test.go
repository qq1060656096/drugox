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

// cacheAdd 用 drugox 版本 v0.1.0 在项目根目录 dir 里执行 cache add，返回输出。
func cacheAdd(t *testing.T, dir string, opts cacheAddOptions) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := runCacheAdd(t.Context(), &out, dir, opts, "v0.1.0", time.Now())
	return out.String(), err
}

// TestCacheAdd 检查没改过的项目加了缓存之后，和生成时就带缓存的项目一字不差。
func TestCacheAdd(t *testing.T) {
	for _, profile := range []string{"empty", "lite", "standard", "tenant-db"} {
		for _, db := range []string{"sqlite", "mysql"} {
			for _, kind := range []string{"memory", "redis"} {
				t.Run(profile+"/"+db+"/"+kind, func(t *testing.T) {
					dir := newProject(t, "--profile", profile, "--db", db)
					modules := projectFiles(t, filepath.Join(dir, "internal"))
					out, err := cacheAdd(t, dir, cacheAddOptions{Kind: kind})
					require.NoError(t, err)
					want := newProject(t, "--profile", profile, "--db", db, "--cache", kind)
					assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
					assert.Equal(t, modules, projectFiles(t, filepath.Join(dir, "internal")), "no module is changed")
					assert.Contains(t, out, "Added the "+kind+" cache to this project (.drugox.yaml now says cache: "+kind+")")
					assert.Contains(t, out, "  config/config.yaml\n")
					assert.NotContains(t, out, "by hand", "an unedited project needs no manual change")
				})
			}
		}
	}
	t.Run("with a queue", func(t *testing.T) {
		// 已经有 docker-compose.yml（Kafka）时往里加 Redis，而不是新建
		dir := newProject(t, "--profile", "standard-queue", "--db", "postgres", "--queue", "kafka")
		out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		want := newProject(t, "--profile", "standard-queue", "--db", "postgres", "--queue", "kafka", "--cache", "redis")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
		assert.Contains(t, out, "Changed files:\n  .env.example\n")
		assert.Contains(t, out, "  docker-compose.yml\n")
		assert.NotContains(t, out, "Created files:")
	})
	t.Run("only some built-in commands", func(t *testing.T) {
		dir := newProject(t, "--commands", "serve,migrate,version")
		_, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		want := newProject(t, "--commands", "serve,migrate,version", "--cache", "redis")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
	})
	t.Run("other app name", func(t *testing.T) {
		dir := newProject(t, "--name", "shop")
		_, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		want := newProject(t, "--name", "shop", "--cache", "redis")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir), "the name comes from app.name in the configuration")
	})
	t.Run("then a queue", func(t *testing.T) {
		// 两个命令先后用：结果和生成时两样都选了一样
		dir := newProject(t, "--profile", "lite")
		_, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		_, err = queueAdd(t, dir, queueAddOptions{Kind: "kafka"})
		require.NoError(t, err)
		want := newProject(t, "--profile", "lite", "--cache", "redis", "--queue", "kafka")
		assert.Equal(t, projectFiles(t, want), projectFiles(t, dir))
	})
}

// TestCacheAddKeepsEdits 检查改过的文件：改动做在认得出的地方，认不出的打印出来，用户的修改都留着。
func TestCacheAddKeepsEdits(t *testing.T) {
	dir := newProject(t, "--profile", "lite")
	config := readText(t, dir, "config/config.yaml")
	config = strings.Replace(config, "max_open_conns: 1 ", "max_open_conns: 2 ", 1) + "\n# mine\nreport:\n  page_size: 50\n"
	writeText(t, dir, "config/config.yaml", config)
	makefile := strings.Replace(readText(t, dir, "Makefile"), ".PHONY: help run", ".PHONY: help seed run", 1) + "\nseed:\n\t@echo seed\n"
	writeText(t, dir, "Makefile", makefile)
	writeText(t, dir, ".env.example", readText(t, dir, ".env.example")+"\n# mine\nREPORT_TOKEN=\n")
	writeText(t, dir, "README.md", "# Ours\n")

	out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
	require.NoError(t, err)

	got := readText(t, dir, "config/config.yaml")
	assert.Contains(t, got, "max_open_conns: 2 ", "the edit is kept")
	assert.Contains(t, got, "report:\n  page_size: 50\n")
	cfg, err := readYAML(filepath.Join(dir, "config/config.yaml"))
	require.NoError(t, err)
	assert.Equal(t, "redis", lookup(cfg, "cache", "bins", "default", "driver"))
	assert.Equal(t, "default", lookup(cfg, "cache", "bins", "default", "connection"))
	assert.NotNil(t, lookup(cfg, "redis", "default", "addrs"))
	assert.Equal(t, 50, lookup(cfg, "report", "page_size"))

	got = readText(t, dir, "Makefile")
	assert.Contains(t, got, "\nup:\n\t$(COMPOSE) up -d --wait\n")
	assert.Contains(t, got, "\ndown:\n\t$(COMPOSE) down\n")
	assert.Contains(t, got, ".PHONY: help seed run", "the edited line is left alone")
	assert.Contains(t, got, "\nseed:\n\t@echo seed\n")

	got = readText(t, dir, ".env.example")
	assert.Contains(t, got, "\nREDIS_ADDR=127.0.0.1:16379\n")
	assert.Contains(t, got, "\n# mine\nREPORT_TOKEN=\n")
	assert.Equal(t, "# Ours\n", readText(t, dir, "README.md"))
	assert.Contains(t, readText(t, dir, "docker-compose.yml"), "\n  redis:\n")
	assert.Contains(t, readText(t, dir, projectFile), "\ncache: redis\n")

	assert.Contains(t, out, "Makefile: 1 change could not be placed, the lines around it have been edited; make it by hand:\n"+
		"  at the beginning of the file:\n  - .PHONY: help run init")
	assert.Contains(t, out, "\n  + .PHONY: help run init migrate-status up down ")
	assert.Contains(t, out, "README.md: ")
	assert.Contains(t, out, " not made, the text around them has been edited\n")
	assert.NotContains(t, out, "config/config.yaml:", "every change to the configuration was placed")
	assert.Contains(t, out, "  make the changes listed above by hand\n  copy the lines added to .env.example into .env\n  make up ")

	t.Run("again after an interrupted run", func(t *testing.T) {
		// 中断在改 .drugox.yaml 之前：别的都改好了，再运行一遍只补上这一处
		before := projectFiles(t, dir)
		writeText(t, dir, projectFile, strings.Replace(before[projectFile], "cache: redis", "cache: none", 1))
		out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		assert.Equal(t, before, projectFiles(t, dir), "nothing is added twice")
		assert.Contains(t, out, "Changed files:\n  .drugox.yaml\n")
		assert.NotContains(t, out, "Created files:")
	})
}

func TestCacheAddExistingFiles(t *testing.T) {
	t.Run("own docker-compose.yml", func(t *testing.T) {
		dir := newProject(t)
		writeText(t, dir, "docker-compose.yml", "services:\n  mine:\n    image: mine\n")
		out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		assert.Equal(t, "services:\n  mine:\n    image: mine\n", readText(t, dir, "docker-compose.yml"), "not overwritten")
		assert.Contains(t, out, "docker-compose.yml already exists with other content; add to it by hand what it lacks of the file a new project gets:\n  + ")
		assert.Contains(t, out, "\n  +   redis:\n")
		assert.Contains(t, readText(t, dir, projectFile), "\ncache: redis\n", "the rest is done")
	})
	t.Run("redis added by hand", func(t *testing.T) {
		// 照以前的文档手工换过驱动、加过 redis 段的项目：配置不动，漏掉的 .env.example、Makefile、docker-compose.yml 补上
		dir := newProject(t)
		config := strings.Replace(readText(t, dir, "config/config.yaml"), `driver: "null"`, "driver: redis\n      connection: default", 1) +
			"\nredis:\n  default:\n    addrs: [\"${REDIS_ADDR}\"]\n"
		writeText(t, dir, "config/config.yaml", config)
		out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis"})
		require.NoError(t, err)
		assert.Equal(t, config, readText(t, dir, "config/config.yaml"), "a second redis section would break the file, so it is left alone")
		assert.Contains(t, out, "config/config.yaml: 2 changes could not be placed, the lines around them have been edited; make them by hand:\n")
		assert.Contains(t, readText(t, dir, ".env.example"), "\nREDIS_ADDR=127.0.0.1:16379\n")
		assert.Contains(t, readText(t, dir, "Makefile"), "\nup:\n")
		assert.FileExists(t, filepath.Join(dir, "docker-compose.yml"))
		assert.Contains(t, readText(t, dir, projectFile), "\ncache: redis\n")
	})
	t.Run("windows line endings", func(t *testing.T) {
		dir := newProject(t)
		config := strings.ReplaceAll(readText(t, dir, "config/config.yaml"), "\n", "\r\n")
		writeText(t, dir, "config/config.yaml", config)
		_, err := cacheAdd(t, dir, cacheAddOptions{Kind: "memory"})
		require.NoError(t, err)
		want := newProject(t, "--cache", "memory")
		assert.Equal(t, strings.ReplaceAll(readText(t, want, "config/config.yaml"), "\n", "\r\n"), readText(t, dir, "config/config.yaml"))
	})
	t.Run("no cache line in the project file", func(t *testing.T) {
		dir := newProject(t)
		writeText(t, dir, projectFile, "db: sqlite\nprofile: empty\n")
		_, err := cacheAdd(t, dir, cacheAddOptions{Kind: "memory"})
		require.NoError(t, err)
		assert.Equal(t, "db: sqlite\nprofile: empty\ncache: memory\n", readText(t, dir, projectFile), "a missing line means none; it is added at the end")
	})
}

func TestCacheAddDryRun(t *testing.T) {
	dir := newProject(t)
	before := projectFiles(t, dir)
	out, err := cacheAdd(t, dir, cacheAddOptions{Kind: "redis", DryRun: true})
	require.NoError(t, err)
	assert.Equal(t, before, projectFiles(t, dir), "nothing is changed")
	assert.Contains(t, out, "Would add the redis cache to this project\n")
	assert.Contains(t, out, "Would create files:\n  docker-compose.yml\n")
	assert.Contains(t, out, "Would change files:\n  .env.example\n  AGENTS.md\n  Makefile\n")
	assert.Contains(t, out, "  .drugox.yaml\n")
	assert.NotContains(t, out, "Next steps:")
}

func TestCacheAddErrors(t *testing.T) {
	tests := []struct {
		name    string
		args    []string // drugox new 的其他参数
		kind    string
		setup   func(t *testing.T, dir string)
		wantErr string
		target  error
	}{
		{name: "invalid cache", kind: "database", wantErr: `invalid cache "database", available: memory, redis`},
		{name: "none", kind: "none", wantErr: `invalid cache "none", available: memory, redis`},
		{name: "already has a cache", args: []string{"--cache", "memory"}, kind: "redis", target: errHasCache,
			wantErr: "this project already has a cache (.drugox.yaml says cache: memory)"},
		{name: "no database", args: []string{"--profile", "hello"}, target: errNoDatabase,
			wantErr: "this project has no database (.drugox.yaml says db: none)"},
		{name: "no go.mod", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, "go.mod"))) },
			wantErr: "go.mod not found in the current directory"},
		{name: "no project file", setup: func(t *testing.T, dir string) { require.NoError(t, os.Remove(filepath.Join(dir, projectFile))) },
			target: errNoProjectFile},
		{name: "other drugox version", setup: func(t *testing.T, dir string) {
			writeText(t, dir, "go.mod", strings.ReplaceAll(readText(t, dir, "go.mod"), "v0.1.0", "v0.2.0"))
		}, target: errVersionMismatch, wantErr: "run go tool drugox cache add memory in the project"},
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
				kind = "memory"
			}
			_, err := cacheAdd(t, dir, cacheAddOptions{Kind: kind})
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

func TestCacheAddCommand(t *testing.T) {
	dir := newProject(t)
	t.Chdir(dir)
	out, err := run(t, "v0.1.0", "cache", "add", "memory", "--dry-run")
	require.NoError(t, err)
	assert.Contains(t, out, "Would add the memory cache to this project")
	out, err = run(t, "v0.1.0", "cache", "add", "memory")
	require.NoError(t, err)
	assert.Contains(t, out, "Added the memory cache to this project")
	assert.Contains(t, out, `a.Cache.Bin("default")`)
	assert.Contains(t, readText(t, dir, projectFile), "\ncache: memory\n")
	_, err = run(t, "v0.1.0", "cache", "add")
	require.Error(t, err)
	_, err = run(t, "v0.1.0", "cache", "add", "memory", "redis")
	require.Error(t, err)
	out, err = run(t, "v0.1.0", "cache")
	require.NoError(t, err)
	assert.Contains(t, out, "Add a cache to a project generated without one", "cache alone prints the help")
}
