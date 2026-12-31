package cli

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.yaml.in/yaml/v3"

	"github.com/qq1060656096/drugox/internal/clilang"
	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mdb"
	"github.com/qq1060656096/drugox/mmigrate"
	"github.com/qq1060656096/drugox/mqueue/database"
)

// run 用 drugox 版本 version 执行命令行 args，返回标准输出和标准错误合在一起的内容。
func run(t *testing.T, version string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	cmd := newRootCommand(t.Context(), version, clilang.Selection{Lang: clilang.SourceLanguage}, testLangEnv(t, nil), &out, &out)
	cmd.SetArgs(args)
	err := cmd.ExecuteContext(t.Context())
	return out.String(), err
}

// newProject 在临时目录里生成 module 为 example.com/demo 的项目（不执行 go mod tidy），args 是其他参数，返回项目目录。
func newProject(t *testing.T, args ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "demo")
	_, err := run(t, "v0.1.0", append([]string{"new", dir, "--mod-path", "example.com/demo", "--no-tidy"}, args...)...)
	require.NoError(t, err)
	return dir
}

// readText 返回项目 dir 里文件 name（/ 分隔）的内容。
func readText(t *testing.T, dir, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	require.NoError(t, err)
	return string(data)
}

// migrationFiles 返回项目 dir 里 migrations/<group>/ 下的迁移文件名，按名字排序。
func migrationFiles(t *testing.T, dir, group string) []string {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(dir, "migrations", group))
	if os.IsNotExist(err) {
		return nil
	}
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

// listFiles 返回目录 dir 下所有文件的相对路径（/ 分隔）。
func listFiles(t *testing.T, dir string) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(os.DirFS(dir), ".", func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			files = append(files, name)
		}
		return err
	})
	require.NoError(t, err)
	return files
}

// readOnlyDir 返回一个新建的只读空目录，测试结束时恢复权限，以便清理临时目录。
// root 不受权限限制，Windows 上目录的只读权限不阻止新建文件，这两种情况跳过测试。
func readOnlyDir(t *testing.T) string {
	t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("directory permissions are not enforced")
	}
	dir := filepath.Join(t.TempDir(), "readonly")
	require.NoError(t, os.Mkdir(dir, 0o755))
	require.NoError(t, os.Chmod(dir, 0o555))
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	return dir
}

// offlineGo 让测试里执行的 go 命令离线运行：不访问模块代理、不切换工具链、不用 go.work，
// 模块缓存和构建缓存放在临时目录里。找不到 go 命令时跳过测试。
func offlineGo(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go command not found")
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOFLAGS", "")
	t.Setenv("GOTOOLCHAIN", "local")
	t.Setenv("GOWORK", "off")
	t.Setenv("GOMODCACHE", t.TempDir())
	t.Setenv("GOCACHE", t.TempDir())
}

func TestVersion(t *testing.T) {
	out, err := run(t, "v1.2.3", "version")
	require.NoError(t, err)
	assert.Regexp(t, `^drugox v1\.2\.3 \(go\S+ \S+/\S+\)\n$`, out)
}

func TestNew(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "Generated project demo from profile empty: "+dir+" (module example.com/demo, drugox v0.1.0)\n")
	assert.Contains(t, out, "  capabilities: --db sqlite --cache none --queue none\n")
	assert.Contains(t, out, "  make init    # apply migrations; safe to repeat\n")
	assert.Contains(t, out, "  make module name=product   # add your first module\n")
	assert.NotContains(t, out, "cp .env.example .env", "nothing to configure")
	assert.NotContains(t, out, "make up")

	files := listFiles(t, dir)
	for _, f := range []string{
		"go.mod", ".drugox.yaml", "Makefile", "Dockerfile", "README.md", "README.en.md", "AGENTS.md", "CLAUDE.md",
		".gitignore", ".air.toml", ".env.example", "config/config.yaml", "cmd/app/main.go", "cmd/app/main_test.go",
		"internal/infra/idbtest/doc.go", "internal/infra/idbtest/idbtest.go", "internal/infra/idbtest/sqlite.go",
		"translations/zh-CN.toml", "migrations/embed.go", "runtime/.gitkeep",
	} {
		assert.Contains(t, files, f)
	}
	for _, f := range []string{
		"internal/infra/idbtest/mysql.go", "docker-compose.yml", "go.mod.tmpl",
	} {
		assert.NotContains(t, files, f)
	}
	for _, f := range files {
		assert.NotContains(t, f, "internal/module/", "the empty profile has no modules")
		assert.NotContains(t, f, "internal/infra/idb/", "only the tenant-db profile chooses databases by tenant")
		assert.False(t, strings.HasSuffix(f, ".tmpl"), f)
		if isText(f) {
			text := readText(t, dir, f)
			for _, s := range []string{"drugox-project", "drugox_project", "drugox/templates", "//go:build drugox_", "{{", "placeholder"} {
				assert.NotContains(t, text, s, "%s contains %q", f, s)
			}
			// 只有 tenant-db 分租户
			assert.NotContains(t, strings.ToLower(text), "tenan", "%s mentions tenants", f)
			assert.NotContains(t, text, "租户", "%s mentions tenants", f)
		}
	}
	assert.Empty(t, migrationFiles(t, dir, "default"), "no module migrations")
	assert.Empty(t, migrationFiles(t, dir, "queue"))

	gomod := readText(t, dir, "go.mod")
	assert.True(t, strings.HasPrefix(gomod, "module example.com/demo\n"), gomod)
	assert.Contains(t, gomod, "require github.com/qq1060656096/drugox v0.1.0\n")
	assert.Contains(t, gomod, "tool github.com/qq1060656096/drugox/cmd/drugox\n")
	s, err := readStack(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "empty"}, s)

	config := readText(t, dir, "config/config.yaml")
	assert.Contains(t, config, "  name: demo")
	assert.Contains(t, config, "driver: \"null\"")
	assert.NotContains(t, config, "\nqueue:")
	assert.Contains(t, config, "\n  default:\n    default:\n")
	assert.Contains(t, config, "\n    default:\n      driver: \"null\"", "the default cache bin")
	assert.NotContains(t, config, "tenant", "no tenant resolution, tenant databases or tenant cache bin")
	assert.NotContains(t, config, "\nredis:")
	assert.Contains(t, readText(t, dir, "Makefile"), "APP_NAME := demo\n")
	readme := readText(t, dir, "README.md")
	assert.Contains(t, readme, "简体中文 | [English](README.en.md)")
	assert.NotContains(t, readme, "## 示例")
	assert.NotContains(t, readme, "## 租户")
	readmeEn := readText(t, dir, "README.en.md")
	assert.Contains(t, readmeEn, "[简体中文](README.md) | English")
	assert.NotContains(t, readmeEn, "## Tenants")
	assert.Contains(t, readText(t, dir, "internal/infra/idbtest/idbtest.go"), "package idbtest")
	assert.Empty(t, readText(t, dir, "translations/zh-CN.toml"), "no interface text outside the modules yet")
}

func TestNewCapabilities(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		files    []string          // 要有的文件
		absent   []string          // 不能有的文件
		contains map[string]string // 文件 → 要包含的内容
		excludes map[string]string // 文件 → 不能包含的内容
		out      []string          // 输出要包含的内容
	}{
		{
			name: "tenant databases come with the tenant-db profile",
			args: []string{"--profile", "tenant-db"},
			files: []string{
				"internal/infra/idb/doc.go", "internal/infra/idb/db.go", "internal/infra/idb/tenant.go",
				"internal/infra/idb/idbtest/idbtest.go", "internal/infra/idbtest/sqlite.go",
			},
			absent: []string{"docker-compose.yml"},
			contains: map[string]string{
				"config/config.yaml":       "\n  tenant:\n",
				"README.md":                "tenant_<id>",
				"README.en.md":             "tenant_<id>",
				".drugox.yaml":             "profile: tenant-db",
				"internal/infra/idb/db.go": "package idb",
				"translations/zh-CN.toml":  "[\"Unknown tenant\"]",
			},
			excludes: map[string]string{".drugox.yaml": "tenant_dbs"},
		},
		{
			name:   "mysql redis kafka",
			args:   []string{"--db", "mysql", "--cache", "redis", "--queue", "kafka"},
			files:  []string{"docker-compose.yml", "internal/infra/idbtest/mysql.go"},
			absent: []string{"internal/infra/idbtest/sqlite.go", "internal/infra/idb/db.go", "docker/mysql/01-tenants.sql"},
			contains: map[string]string{
				"config/config.yaml": "driver: kafka",
				".env.example":       "KAFKA_BOOTSTRAP_SERVERS",
				"docker-compose.yml": "redis",
				"Dockerfile":         "CGO_ENABLED=0",
				"Makefile":           "consumer:",
			},
			excludes: map[string]string{"Makefile": "CGO_ENABLED := 1"},
			out:      []string{"cp .env.example .env", "make up      # start MySQL, Redis, Kafka", "create topics and consumer groups"},
		},
		{
			name:     "database queue",
			args:     []string{"--queue", "database"},
			absent:   []string{"docker-compose.yml", "internal/module/book/module.go", "internal/module/bookimport/module.go"},
			contains: map[string]string{"config/config.yaml": "runtime/queue.db", "Makefile": "queue topic create --all", "Dockerfile": "CGO_ENABLED=1"},
			excludes: map[string]string{"config/config.yaml": "book.import", ".drugox.yaml": "profile: lite", "README.md": "## 示例"},
		},
		{
			name:     "mysql tenant databases",
			args:     []string{"--db", "mysql", "--profile", "tenant-db"},
			files:    []string{"docker/mysql/01-tenants.sql"},
			contains: map[string]string{"config/config.yaml": "tenant_a:", "docker/mysql/01-tenants.sql": "tenant_b", ".env.example": "DB_TENANT_A_DSN"},
		},
		{
			name:     "memory cache",
			args:     []string{"--cache", "memory"},
			contains: map[string]string{"config/config.yaml": "driver: memory"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			out, err := run(t, "v0.1.0", append([]string{"new", dir, "--mod-path", "example.com/demo", "--no-tidy"}, tt.args...)...)
			require.NoError(t, err)
			files := listFiles(t, dir)
			for _, f := range tt.files {
				assert.Contains(t, files, f)
			}
			for _, f := range tt.absent {
				assert.NotContains(t, files, f)
			}
			for f, s := range tt.contains {
				assert.Contains(t, readText(t, dir, f), s, f)
			}
			for f, s := range tt.excludes {
				assert.NotContains(t, readText(t, dir, f), s, f)
			}
			for _, s := range tt.out {
				assert.Contains(t, out, s)
			}
		})
	}

	queue := newProject(t, "--queue", "database", "--db", "mysql")
	assert.Equal(t, []string{"000001_20261215_create_mqueue_tables.mqueue.mysql.sql"}, migrationFiles(t, queue, "queue"),
		"the name does not depend on the day, so that projects can share a queue database")
	assert.Empty(t, migrationFiles(t, newProject(t, "--queue", "kafka"), "queue"), "kafka keeps no tables")
}

// TestNewCommands 检查 --commands、--no-commands：main.go 写上 BuiltinCommands，开发用的 make 目标带标签，
// 没有 serve 时没有 HTTP 的配置、make run 和 Dockerfile 的默认命令。
func TestNewCommands(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy", "--commands", "version,job", "--queue", "database")
	require.NoError(t, err)
	assert.Contains(t, out, "  built-in commands: job, version (make init and the other development targets build with -tags drugox_app_all_commands to get all of them)\n")
	assert.Contains(t, out, "  go run ./cmd/app --help   # list the commands of the app\n")
	assert.NotContains(t, out, "make run")

	assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\tBuiltinCommands: []string{\"job\", \"version\"},\n")
	makefile := readText(t, dir, "Makefile")
	for _, s := range []string{
		"\tgo run -tags drugox_app_all_commands ./cmd/app migrate up\n",
		"\tgo run -tags drugox_app_all_commands ./cmd/app queue topic create --all\n",
		"\tgo run -tags drugox_app_all_commands ./cmd/app queue consumer run --all\n",
		"\tgo run -tags drugox_app_all_commands ./cmd/app lang extract\n",
		"build-ops:\n\tgo build -trimpath -tags drugox_app_all_commands -o bin/$(APP_NAME)-ops ./cmd/app\n",
		"\tgo build -trimpath -o bin/$(APP_NAME) ./cmd/app\n",
	} {
		assert.Contains(t, makefile, s)
	}
	for _, s := range []string{"\nrun:", "help run", "AIR"} {
		assert.NotContains(t, makefile, s)
	}
	assert.NotContains(t, listFiles(t, dir), ".air.toml")
	dockerfile := readText(t, dir, "Dockerfile")
	assert.True(t, strings.HasPrefix(dockerfile, "# build："), dockerfile)
	for _, s := range []string{"AS dev", "EXPOSE", `CMD ["serve"]`} {
		assert.NotContains(t, dockerfile, s)
	}
	assert.NotContains(t, readText(t, dir, "config/config.yaml"), "\nhttp:")
	assert.NotContains(t, readText(t, dir, ".env.example"), "HTTP_ADDR")
	readme := readText(t, dir, "README.md")
	assert.Contains(t, readme, "| 自带命令 | `job`、`version` |")
	assert.Contains(t, readme, "## 自带命令")
	assert.Contains(t, readme, "（发布的程序要有 `queue` 命令运行消费者，本项目没有）")
	assert.NotContains(t, readme, "curl")
	assert.NotContains(t, readme, "### 带消息队列的模块")
	readmeEn := readText(t, dir, "README.en.md")
	assert.Contains(t, readmeEn, "| Built-in commands | `job`, `version` |")
	assert.Contains(t, readmeEn, "## Built-in commands")
	assert.NotContains(t, readmeEn, "curl")
	agents := readText(t, dir, "AGENTS.md")
	assert.Contains(t, agents, "（`job`、`version`）")
	assert.Contains(t, agents, "| HTTP 接口 | 不能加：发布的程序没有 `serve` |")
	s, err := readStack(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "empty"}, s, "the list lives in main.go only")

	t.Run("with serve", func(t *testing.T) {
		dir := newProject(t, "--commands", "serve,migrate")
		assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "BuiltinCommands: []string{\"serve\", \"migrate\"},")
		assert.Contains(t, listFiles(t, dir), ".air.toml")
		assert.Contains(t, readText(t, dir, "Makefile"), "\nrun:\n")
		assert.Contains(t, readText(t, dir, "Dockerfile"), `CMD ["serve"]`)
		assert.Contains(t, readText(t, dir, "config/config.yaml"), "\nhttp:\n")
		assert.Contains(t, readText(t, dir, "README.md"), "（发布的程序要有 `job` 命令，本项目没有）")
	})
	t.Run("no commands", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy", "--no-commands", "--dry-run")
		require.NoError(t, err)
		assert.Contains(t, out, "  built-in commands: none (")
		assert.NotContains(t, out, ".air.toml")
		assert.NoDirExists(t, dir)

		dir = newProject(t, "--no-commands")
		main := readText(t, dir, "cmd/app/main.go")
		assert.Contains(t, main, "\t\t// 发布的程序不挂自带命令；")
		assert.Contains(t, main, "\t\tBuiltinCommands: []string{},\n")
		assert.Contains(t, readText(t, dir, "README.md"), "只有模块自己的命令，没有自带命令")
	})
}

// TestNewComposeName 检查 docker-compose.yml 的项目名是 drugox new 的项目名，不随目录名变：
// 不同项目的目录同名时容器和数据卷不会混在一起，改目录名也还用原来的数据卷。
func TestNewComposeName(t *testing.T) {
	for _, p := range []string{"empty", "saas", "tenant-db"} {
		// 全是数字的名字在 YAML 里也要是字符串，否则 docker compose 报 name must be a string
		for _, name := range []string{"shop", "2048"} {
			t.Run(p+"/"+name, func(t *testing.T) {
				dir := filepath.Join(t.TempDir(), "backend")
				_, err := run(t, "v0.1.0", "new", dir, "--name", name, "--mod-path", "example.com/shop", "--no-tidy", "--profile", p, "--db", "mysql")
				require.NoError(t, err)
				cfg, err := readYAML(filepath.Join(dir, "docker-compose.yml"))
				require.NoError(t, err)
				assert.Equal(t, name, lookup(cfg, "name"))
			})
		}
	}
}

// TestNewComposePorts 检查 docker-compose.yml 的端口都只绑在本机：这些服务用的是示例密码或者没有密码，
// 不能让同一个网络里的其他机器连上。
func TestNewComposePorts(t *testing.T) {
	for _, p := range []string{"empty", "saas", "tenant-db"} {
		for _, db := range []string{"mysql", "postgres", "sqlserver", "oracle"} {
			t.Run(p+"/"+db, func(t *testing.T) {
				dir := newProject(t, "--profile", p, "--db", db, "--cache", "redis", "--queue", "kafka")
				cfg, err := readYAML(filepath.Join(dir, "docker-compose.yml"))
				require.NoError(t, err)
				services, ok := lookup(cfg, "services").(map[string]any)
				require.True(t, ok)
				require.Len(t, services, 3)
				for name := range services {
					ports, ok := lookup(services, name, "ports").([]any)
					require.True(t, ok, name)
					require.NotEmpty(t, ports, name)
					for _, port := range ports {
						assert.Regexp(t, `^127\.0\.0\.1:\$\{[A-Z]+_PORT:-\d+\}:\d+$`, port, name)
					}
				}
			})
		}
	}
}

// TestNewIgnoresEnvFiles 检查 .gitignore 忽略 .env 和它的各种变体（如 --env-file 用的 .env.prod），只提交 .env.example；
// .dockerignore 里的写法和它一样。
func TestNewIgnoresEnvFiles(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, p := range []string{"empty", "hello"} {
		t.Run(p, func(t *testing.T) {
			dir := newProject(t, "--profile", p)
			for _, args := range [][]string{{"init", "-q"}, {"check-ignore", ".env", ".env.prod", ".env.bak", ".env.example"}} {
				cmd := exec.CommandContext(t.Context(), "git", args...)
				cmd.Dir = dir
				out, err := cmd.Output()
				require.NoError(t, err)
				if args[0] == "check-ignore" {
					assert.Equal(t, ".env\n.env.prod\n.env.bak\n", string(out))
				}
			}
			for _, f := range []string{".gitignore", ".dockerignore"} {
				assert.Contains(t, readText(t, dir, f), "\n.env\n.env.*\n!.env.example\n", f)
			}
		})
	}
}

// TestNewDatabases 对每种数据库生成带 tenant-db 示例（租户库、数据库队列）的项目，检查驱动、测试辅助、配置、
// 开发用的服务和迁移都是这种数据库的，再在项目里生成一个模块，迁移也是这种数据库的。
func TestNewDatabases(t *testing.T) {
	drivers := []string{"cmd/app/driver.go", "cmd/app/driver_postgres.go", "cmd/app/driver_sqlserver.go", "cmd/app/driver_oracle.go"}
	helpers := []string{"sqlite.go", "mysql.go", "postgres.go", "sqlserver.go", "oracle.go"}
	inits := []string{"docker/mysql/01-tenants.sql", "docker/postgres/01-tenants.sql", "docker/sqlserver/01-databases.sql", "docker/oracle/01-tenants.sql"}
	tests := []struct {
		db       string
		driver   string            // cmd/app 里导入驱动的文件，MySQL 由 app 导入，没有
		init     string            // docker compose 第一次启动时建库的 SQL，没有时为空
		cgo      bool              // 编译要开 cgo
		contains map[string]string // 文件 → 要包含的内容
	}{
		{db: "sqlite", driver: "cmd/app/driver.go", cgo: true,
			contains: map[string]string{"config/config.yaml": "runtime/tenant_b.db", "README.md": "| 业务库 | SQLite"}},
		{db: "mysql", init: "docker/mysql/01-tenants.sql",
			contains: map[string]string{"docker/mysql/01-tenants.sql": "CREATE DATABASE IF NOT EXISTS tenant_b", "README.md": "| 业务库 | MySQL"}},
		{db: "postgres", driver: "cmd/app/driver_postgres.go", init: "docker/postgres/01-tenants.sql",
			contains: map[string]string{
				"docker/postgres/01-tenants.sql": "CREATE SCHEMA IF NOT EXISTS tenant_b;",
				"docker-compose.yml":             "image: postgres:",
				".env.example":                   "DB_DSN=postgres://postgres:drugox@127.0.0.1:15432/demo?sslmode=disable",
				"README.md":                      "租户 `<id>` 的库是 schema `tenant_<id>`",
				"README.en.md":                   "tenant `<id>` uses schema `tenant_<id>`",
			}},
		{db: "sqlserver", driver: "cmd/app/driver_sqlserver.go", init: "docker/sqlserver/01-databases.sql",
			contains: map[string]string{
				"docker/sqlserver/01-databases.sql": "IF DB_ID(N'tenant_b') IS NULL CREATE DATABASE [tenant_b] COLLATE Latin1_General_100_CI_AS_SC;",
				"docker-compose.yml":                "/docker/sqlserver/01-databases.sql",
				".env.example":                      "DB_TENANT_A_DSN=sqlserver://sa:Drugox_2026@127.0.0.1:11433?database=tenant_a&encrypt=disable",
				"README.md":                         "| 业务库 | SQL Server",
			}},
		{db: "oracle", driver: "cmd/app/driver_oracle.go", init: "docker/oracle/01-tenants.sql", cgo: true,
			contains: map[string]string{
				"docker/oracle/01-tenants.sql": "CREATE USER tenant_b NO AUTHENTICATION QUOTA UNLIMITED ON USERS;",
				"docker-compose.yml":           "image: gvenzl/oracle-free:",
				".env.example":                 "DB_DSN=oracle://demo:drugox@127.0.0.1:11521/FREEPDB1",
				"Dockerfile":                   "oraclelinux9-instantclient",
				"README.md":                    "Oracle Instant Client",
			}},
	}
	for _, tt := range tests {
		t.Run(tt.db, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", "tenant-db", "--db", tt.db, "--no-tidy")
			require.NoError(t, err)
			assert.Contains(t, out, "--db "+tt.db+" ")
			s, err := readStack(t.Context(), dir)
			require.NoError(t, err)
			assert.Equal(t, tt.db, s.DB)

			files := listFiles(t, dir)
			for _, f := range drivers {
				assert.Equal(t, f == tt.driver, slices.Contains(files, f), f)
			}
			for _, f := range helpers {
				assert.Equal(t, f == tt.db+".go", slices.Contains(files, "internal/infra/idbtest/"+f), "idbtest/"+f)
			}
			for _, f := range inits {
				assert.Equal(t, f == tt.init, slices.Contains(files, f), f)
			}
			assert.Equal(t, tt.db != "sqlite", slices.Contains(files, "docker-compose.yml"))
			for _, f := range files {
				if isText(f) {
					text := readText(t, dir, f)
					markers := []string{"//go:build drugox_", "drugox:if", "drugox:end"}
					if !strings.HasPrefix(f, "internal/module/") { // 模块里有翻译用的 {{.Name}}
						markers = append(markers, "{{")
					}
					for _, s := range markers {
						assert.NotContains(t, text, s, "%s contains %q", f, s)
					}
				}
			}

			config := readText(t, dir, "config/config.yaml")
			conns := 4 // 默认库、两个租户库和队列库
			assert.Equal(t, tt.db == "sqlite", strings.Contains(config, "max_concurrent_writes: 8"), "only SQLite limits lending writes by default")
			assert.Equal(t, conns, strings.Count(config, "driver: "+tt.db), "business, tenant and queue use %s", tt.db)
			assert.Equal(t, tt.cgo, strings.Contains(readText(t, dir, "Makefile"), "CGO_ENABLED := 1"))
			assert.Equal(t, tt.cgo, strings.Contains(readText(t, dir, "Dockerfile"), "CGO_ENABLED=1"))
			for f, s := range tt.contains {
				assert.Contains(t, readText(t, dir, f), s, f)
			}

			// 示例的迁移在租户库的分组，队列的表和 mqueue database 驱动给出的一致
			tenant := migrationFiles(t, dir, "tenant")
			require.Len(t, tenant, 4)
			assert.Equal(t, "000004_"+today()+"_add_outbox_lease.notice."+tt.db+".sql", tenant[3])
			assert.Contains(t, readText(t, dir, "migrations/tenant/"+tenant[3]), "lease_until_ms")
			for _, name := range tenant {
				assert.True(t, strings.HasSuffix(name, "."+tt.db+".sql"), name)
			}
			queue := migrationFiles(t, dir, "queue")
			require.Equal(t, []string{"000001_20261215_create_mqueue_tables.mqueue." + tt.db + ".sql"}, queue)
			schema, err := database.Schema(tt.db)
			require.NoError(t, err)
			assert.Equal(t, schema, readText(t, dir, "migrations/queue/"+queue[0]))

			// 生成的模块不分租户，迁移在共享业务库的分组
			_, err = moduleNew(t, dir, moduleNewOptions{Name: "order_item"}, "v0.1.0")
			require.NoError(t, err)
			name := "000001_" + today() + "_create_order_items.order_item." + tt.db + ".sql"
			assert.Equal(t, []string{name}, migrationFiles(t, dir, "default"))
			migration := readText(t, dir, "migrations/default/"+name)
			assert.Contains(t, migration, "idx_order_items_status")
			assert.NotContains(t, migration, "tenant")
		})
	}
}

// today 返回今天（本地时区）的日期，迁移文件名里的格式。
func today() string { return time.Now().Format("20060102") }

func TestNewProfiles(t *testing.T) {
	for _, ex := range profiles[1:] {
		if ex.NoStack || ex.Name == "saas" || ex.Name == "wecom-bot" {
			continue // 这几个不是图书示例：hello 见 TestNewHello，wecom-bot 见 TestNewWeComBot，saas 见 TestNewSaaS
		}
		t.Run(ex.Name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", ex.Name, "--no-tidy")
			require.NoError(t, err)
			assert.Contains(t, out, "Generated project demo from profile "+ex.Name+": ")
			assert.NotContains(t, out, "make module", "the profile already has modules")

			s, err := readStack(t.Context(), dir)
			require.NoError(t, err)
			want, err := resolveStack(t.Context(), newOptions{}, ex)
			require.NoError(t, err)
			assert.Equal(t, want, s)

			main := readText(t, dir, "cmd/app/main.go")
			for _, mod := range ex.Modules {
				assert.DirExists(t, filepath.Join(dir, "internal/module", mod))
				assert.NoDirExists(t, filepath.Join(dir, "internal/module", mod, "_templates"))
				assert.Contains(t, main, "\t\"example.com/demo/internal/module/"+mod+"\"\n")
				assert.Contains(t, main, "\t\t\t"+mod+".Module(")
			}
			assert.NoDirExists(t, filepath.Join(dir, "internal/module/product"), "the template module is not copied")
			// 只有 tenant-db 分租户：模块每个租户一个库，经过 idb 选库；别的 profile 的模块直接用应用的默认库，整个项目不提租户
			tenantDBs := ex.Name == "tenant-db"
			bookData := "mdb.Default.DB(ctx)"
			if tenantDBs {
				bookData = "Tenancy.DB(ctx)"
			}
			assert.Contains(t, readText(t, dir, "internal/module/book/data/book.go"), bookData)
			files := listFiles(t, dir)
			assert.Equal(t, tenantDBs, slices.Contains(files, "internal/infra/idb/db.go"), "idb")
			assert.Equal(t, tenantDBs, slices.Contains(files, "internal/infra/idb/idbtest/idbtest.go"), "idb/idbtest")
			assert.Contains(t, files, "internal/infra/idbtest/sqlite.go")
			for _, f := range files {
				if !isText(f) {
					continue
				}
				text := readText(t, dir, f)
				assert.NotContains(t, text, "drugox:", "%s keeps a feature marker", f)
				if !tenantDBs {
					assert.NotContains(t, strings.ToLower(text), "tenan", "%s mentions tenants", f)
					assert.NotContains(t, text, "租户", "%s mentions tenants", f)
				}
			}

			// 模块的迁移按注册顺序从 1 编号，模块标签和数据库都对；有租户库时在 tenant 分组
			group, other := "default", "tenant"
			if tenantDBs {
				group, other = other, group
			}
			assert.Empty(t, migrationFiles(t, dir, other))
			var modules []string
			for i, name := range migrationFiles(t, dir, group) {
				f, ok := mmigrate.ParseFile(name)
				require.True(t, ok, name)
				assert.Equal(t, i+1, f.Version, name)
				assert.Equal(t, "sqlite", f.Driver, name)
				if len(modules) == 0 || modules[len(modules)-1] != f.Module {
					modules = append(modules, f.Module)
				}
			}
			assert.Equal(t, ex.Modules[:len(modules)], modules)
			assert.Equal(t, ex.Queue == "database", len(migrationFiles(t, dir, "queue")) == 1)

			config := readText(t, dir, "config/config.yaml")
			assert.Equal(t, tenantDBs, strings.Contains(config, "\ntenant:\n"), "tenant resolution")
			assert.Equal(t, tenantDBs, strings.Contains(config, "\n  tenant:\n"), "tenant databases")
			assert.Equal(t, tenantDBs, strings.Contains(config, "\n    tenant:\n      driver: "), "the cache bin of modules with tenants")
			if ex.NeedsQueue {
				assert.Contains(t, config, "\n    topics:\n")
				assert.Contains(t, config, "\n    consumers:\n")
			} else {
				assert.NotContains(t, config, "\nqueue:")
			}
			readme, readmeEn := readText(t, dir, "README.md"), readText(t, dir, "README.en.md")
			assert.Contains(t, readme, "## 示例\n")
			assert.Equal(t, tenantDBs, strings.Contains(readme, "## 租户\n"))
			assert.Equal(t, tenantDBs, strings.Contains(readmeEn, "## Tenants\n"))
			assert.Contains(t, readme, "profile `"+ex.Name+"`")
			assert.Contains(t, readmeEn, "## Example\n")
			assert.Contains(t, readmeEn, "the profile `"+ex.Name+"`")
			for _, text := range []string{readme, readmeEn} {
				assert.NotContains(t, text, "{{")
				assert.NotContains(t, text, "placeholder")
			}
		})
	}

	// 各示例的配置片段：book.importer 的消费组、notice 的配置段
	dir := newProject(t, "--profile", "standard-queue")
	config := readText(t, dir, "config/config.yaml")
	assert.Contains(t, config, "      - group_id: notice.notifier")
	assert.Contains(t, config, "\nnotice:\n  publish_after_commit: true")
	lending := profileConfigSection(t, config, "lending")
	assert.Equal(t, false, lending["fail_return"])
	assert.Equal(t, 8, lending["max_concurrent_writes"])
	assert.NotContains(t, config, "book.import", "only the profile's own modules")
	dir = newProject(t, "--profile", "queue", "--db", "mysql")
	config = readText(t, dir, "config/config.yaml")
	assert.Contains(t, config, "      - name: book.import ")
	assert.Contains(t, config, "      - name: bookimport ")
	for _, name := range migrationFiles(t, dir, "default") {
		assert.True(t, strings.HasSuffix(name, ".mysql.sql"), name)
	}
	assert.NotContains(t, config, "acks:", "the database queue has no Kafka settings")

	// Kafka 的生产者还要 acks、enable_idempotence、compression_type
	for _, ex := range []string{"queue", "standard-queue"} {
		config = readText(t, newProject(t, "--profile", ex, "--queue", "kafka"), "config/config.yaml")
		for _, line := range []string{"\n        acks: all ", "\n        enable_idempotence: true ", "\n        compression_type: zstd "} {
			assert.Contains(t, config, line, ex)
		}
	}
}

// profileConfigSection 只读生成的配置段，保留环境变量占位符，不要求键按固定顺序出现。
func profileConfigSection(t *testing.T, config, name string) map[string]any {
	t.Helper()
	var sections map[string]any
	require.NoError(t, yaml.Unmarshal([]byte(config), &sections))
	section, ok := sections[name].(map[string]any)
	require.True(t, ok, "missing configuration section %s", name)
	return section
}

// TestNewSaaS 检查 profile saas：八个模块按依赖的顺序注册，一个公共库加两个业务库，租户不从请求头来，
// 签名密钥是必填的环境变量，所以用 SQLite 时也提示复制 .env。
func TestNewSaaS(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", "saas", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "Generated project demo from profile saas: "+dir+" (module example.com/demo, drugox v0.1.0)\n"+
		"  capabilities: --db sqlite --cache none --queue none\n")
	assert.Contains(t, out, "\n  cd "+dir+"\n  cp .env.example .env\n  make init    # apply migrations; safe to repeat\n", "the signing secret is required")
	assert.NotContains(t, out, "make up", "SQLite needs no services")
	assert.NotContains(t, out, "make module", "the profile already has modules")

	s, err := readStack(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "sqlite", Cache: "none", Queue: "none", Profile: "saas"}, s)

	files := listFiles(t, dir)
	main := readText(t, dir, "cmd/app/main.go")
	modules := []string{"verification", "account", "tenants", "oauth", "roles", "employees", "apps", "goods"}
	var registered strings.Builder
	for _, mod := range modules {
		assert.Contains(t, main, "\t\"example.com/demo/internal/module/"+mod+"\"\n")
		registered.WriteString("\t\t\t" + mod + ".Module(),\n")
		for _, f := range []string{"module.go", "entry/doc.go", "service/doc.go", "biz/doc.go", "data/doc.go", "translations/zh-CN.toml"} {
			assert.Contains(t, files, "internal/module/"+mod+"/"+f)
		}
	}
	assert.Contains(t, main, registered.String(), "modules are registered after the ones they require")
	for _, pkg := range []string{"idb", "iauth", "icontact", "isequence"} {
		assert.Contains(t, files, "internal/infra/"+pkg+"/doc.go")
	}
	// 在其他架构上生成的项目也要保留 ARM64 文件和构建条件，由目标平台选择实现。
	assert.Contains(t, files, "internal/infra/iauth/password_arm64.go")
	assert.Contains(t, readText(t, dir, "internal/infra/iauth/password_arm64.go"), "//go:build arm64 && gc && !purego")
	assert.Contains(t, readText(t, dir, "go.mod"), "github.com/go-encryptions/argon2 v0.2.0")
	assert.Contains(t, files, "internal/infra/idbtest/sqlite.go")

	// 公共库八个迁移、业务库两个，各从 1 编号，只有项目用的那种数据库的文件
	checkMigrations := func(t *testing.T, dir, driver string) {
		t.Helper()
		for group, want := range map[string][]string{
			"default":  {"sequence", "verification", "account", "tenants", "oauth", "apps", "roles", "employees"},
			"business": {"goods", "sequence"},
		} {
			var got []string
			for i, name := range migrationFiles(t, dir, group) {
				f, ok := mmigrate.ParseFile(name)
				require.True(t, ok, name)
				assert.Equal(t, i+1, f.Version, name)
				assert.Equal(t, driver, f.Driver, name)
				got = append(got, f.Module)
			}
			assert.Equal(t, want, got, "modules of the migrations in the group %s", group)
		}
		assert.Empty(t, migrationFiles(t, dir, "queue"), "no database queue")
	}
	checkMigrations(t, dir, "sqlite")
	assert.Contains(t, files, "migrations/schema_test.go")

	for _, f := range files {
		assert.NotContains(t, f, "internal/module/book", "saas is not a book example")
		assert.False(t, strings.HasPrefix(f, "docker"), "%s: SQLite needs no services", f)
		if !isText(f) {
			continue
		}
		text := readText(t, dir, f)
		markers := []string{"drugox-project", "drugox_project", "drugox/templates", "//go:build drugox_", "placeholder", "drugox:"}
		if !strings.HasPrefix(f, "internal/module/") { // 模块里有翻译用的 {{.Name}}
			markers = append(markers, "{{")
		}
		for _, s := range markers {
			assert.NotContains(t, text, s, "%s contains %q", f, s)
		}
	}

	config := readText(t, dir, "config/config.yaml")
	assert.Contains(t, config, "\n  business:\n")
	assert.Contains(t, config, "\n    default:\n      driver: sqlite\n      dsn: \"runtime/shop_biz_01.db?")
	assert.NotContains(t, config, "\n    shop_biz_01:\n", "the default business database is configured only once")
	assert.Contains(t, config, "\n    shop_biz_02:\n")
	assert.Contains(t, config, "runtime/shop_biz_02.db?")
	assert.Equal(t, 3, strings.Count(config, "\n      driver: sqlite"), "one shared database and two business databases")
	assert.Contains(t, config, "\nverification:\n  overseas_codes: []")
	assert.Contains(t, config, "\ntenants:\n  default_time_zone: Asia/Shanghai")
	oauth := profileConfigSection(t, config, "oauth")
	assert.Equal(t, "${OAUTH_SIGNING_SECRET}", oauth["signing_secret"])
	assert.Equal(t, 2, profileConfigSection(t, config, "tenants")["max_concurrent_registration_db"])
	assert.Equal(t, 8, oauth["max_concurrent_auth"])
	assert.Equal(t, 32, oauth["max_concurrent_refresh"])
	assert.NotContains(t, config, "\ntenant:\n", "the tenant comes from the token, not from the request header")
	assert.NotContains(t, config, "\n    tenant:\n", "no cache bin by tenant")
	assert.NotContains(t, config, "\nqueue:")
	assert.Regexp(t, `(?m)^OAUTH_SIGNING_SECRET=.{32,}$`, readText(t, dir, ".env.example"), "the signing secret has at least 32 bytes")

	readme, readmeEn := readText(t, dir, "README.md"), readText(t, dir, "README.en.md")
	assert.Contains(t, readme, "profile `saas`")
	assert.Contains(t, readme, "## 示例\n")
	assert.Contains(t, readmeEn, "the profile `saas`")
	assert.Contains(t, readmeEn, "## Example\n")
	for _, text := range []string{readme, readmeEn} {
		assert.Contains(t, text, "mdb.Default.DB(ctx)")
		assert.Contains(t, text, "idb.Public.DB(ctx)")
		assert.Contains(t, text, "idb.BusinessMiddleware(a.DB, business)")
		assert.Contains(t, text, "idb.Business.DB(ctx)")
		assert.Contains(t, text, "idb.Business.WithDB(ctx, tx)")
		assert.Contains(t, text, "idb.Business.Transaction")
		assert.NotContains(t, text, "defer release()")
		assert.Contains(t, text, "```bash\ncp .env.example .env ")
	}

	t.Run("mysql", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", "saas", "--db", "mysql", "--no-tidy")
		require.NoError(t, err)
		assert.Equal(t, 1, strings.Count(out, "cp .env.example .env"))
		assert.Contains(t, out, "make up      # start MySQL")
		checkMigrations(t, dir, "mysql")

		files := listFiles(t, dir)
		assert.Contains(t, files, "docker/mysql/01-business.sql")
		for _, f := range []string{"docker/postgres/01-business.sql", "docker/oracle/01-business.sql", "docker/sqlserver/01-databases.sql", "docker/mysql/01-tenants.sql"} {
			assert.NotContains(t, files, f)
		}
		script := readText(t, dir, "docker/mysql/01-business.sql")
		assert.Contains(t, script, "CREATE DATABASE IF NOT EXISTS shop_biz_01 ")
		assert.Contains(t, script, "CREATE DATABASE IF NOT EXISTS shop_biz_02 ")
		assert.Contains(t, readText(t, dir, "docker-compose.yml"), "./docker/mysql:/docker-entrypoint-initdb.d:ro")
		config := readText(t, dir, "config/config.yaml")
		assert.NotContains(t, config, "db_names:")
		assert.NotContains(t, profileConfigSection(t, config, "tenants"), "max_concurrent_registration_db")
		assert.NotContains(t, profileConfigSection(t, config, "oauth"), "max_concurrent_auth")
		assert.NotContains(t, profileConfigSection(t, config, "oauth"), "max_concurrent_refresh")
		env := readText(t, dir, ".env.example")
		assert.NotContains(t, config, "shop_biz_01:")
		assert.Contains(t, config, "\n      max_idle_conns: 50 ")
		assert.Contains(t, config, "\n      max_idle_conns: 25\n      max_open_conns: 25\n")
		assert.NotContains(t, env, "DB_BUSINESS1_DSN")
		assert.Contains(t, config, `dsn: "${DB_BUSINESS_DSN}"`)
		assert.NotContains(t, env, "DB_BUSINESS_USER=")
		assert.NotContains(t, env, "DB_BUSINESS_PASSWORD=")
		src, err := mconfig.Load(filepath.Join(dir, "config/config.yaml"),
			mconfig.WithEnvFile(filepath.Join(dir, ".env.example")),
			mconfig.WithLookupEnv(func(string) (string, bool) { return "", false }),
		)
		require.NoError(t, err)
		var dbs mdb.Config
		require.NoError(t, src.Decode("database", &dbs))
		assert.Contains(t, dbs["default"]["default"].DSN, "/demo?")
		require.Len(t, dbs["business"], 1)
		first := dbs["business"]["default"]
		assert.Equal(t, "mysql", first.Driver)
		assert.Contains(t, first.DSN, "@tcp(127.0.0.1:13306)/shop_biz_01?")
		assert.Equal(t, 25, first.MaxIdleConns)
		assert.False(t, src.Has("tenants.business"))
		main := readText(t, dir, "cmd/app/main.go")
		assert.Contains(t, main, "idb.PrepareConnections")
		assert.Contains(t, main, "tenants.PrepareMigrations")
		assert.Contains(t, env, "\nOAUTH_SIGNING_SECRET=")
		assert.Equal(t, 2, strings.Count(env, "&loc=UTC&"), "the public and business databases keep times in UTC")
		assert.NotContains(t, env, "loc=Local")
	})
}

// TestNewOraclePools 检查 Oracle 项目的每个连接池都留住全部连接：反复新建连接会超过监听器的处理速度，报 ORA-12516。
func TestNewOraclePools(t *testing.T) {
	for _, profile := range []string{"empty", "lite", "standard", "queue", "standard-queue", "tenant-db", "saas", "wecom-bot"} {
		t.Run(profile, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", profile, "--db", "oracle", "--queue", "database", "--no-tidy")
			require.NoError(t, err)
			src, err := mconfig.Load(filepath.Join(dir, "config/config.yaml"),
				mconfig.WithEnvFile(filepath.Join(dir, ".env.example")),
				mconfig.WithLookupEnv(func(string) (string, bool) { return "", false }))
			require.NoError(t, err)
			var dbs mdb.Config
			require.NoError(t, src.Decode("database", &dbs))
			require.Contains(t, dbs, "queue")
			for group, conns := range dbs {
				for name, c := range conns {
					assert.NotZero(t, c.MaxOpenConns, "%s.%s", group, name)
					assert.Equal(t, c.MaxOpenConns, c.MaxIdleConns, "%s.%s", group, name)
				}
			}
		})
	}
}

// TestNewHello 检查 profile hello：只有 HTTP、配置、日志、多语言和 hello 模块，没有数据库、缓存、队列和迁移，
// 在生成的项目里 module new、migrate new 都拒绝。
func TestNewHello(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", "hello", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "Generated project demo from profile hello: "+dir+" (module example.com/demo, drugox v0.1.0)\n"+
		"  capabilities: no database, cache or message queue\n")
	assert.Contains(t, out, "\n  cd "+dir+"\n  cp .env.example .env\n  make run     # start the HTTP server on :8080\n")
	for _, s := range []string{"make init", "make up", "make module", "--db"} {
		assert.NotContains(t, out, s)
	}

	assert.ElementsMatch(t, []string{
		".air.toml", ".dockerignore", ".drugox.yaml", ".env.example", ".gitignore", "AGENTS.md", "CLAUDE.md", "Dockerfile", "Makefile",
		"README.en.md", "README.md", "cmd/app/main.go", "cmd/app/main_test.go", "config/config.yaml", "go.mod",
		"internal/module/hello/handler.go", "internal/module/hello/handler_test.go", "internal/module/hello/module.go",
		"internal/module/hello/translations/zh-CN.toml", "runtime/.gitkeep", "translations/zh-CN.toml",
	}, listFiles(t, dir))
	for _, f := range listFiles(t, dir) {
		if !isText(f) {
			continue
		}
		text := readText(t, dir, f)
		for _, s := range []string{"drugox-project", "drugox_project", "drugox/templates", "//go:build drugox_", "placeholder", "drugox:if", "租户"} {
			assert.NotContains(t, text, s, "%s contains %q", f, s)
		}
		assert.NotContains(t, strings.ToLower(text), "tenan", "%s mentions tenants", f)
		// 配置、入口和模块里不提数据库；README、AGENTS.md、.drugox.yaml 要说明它没有
		if strings.HasPrefix(f, "config/") || strings.HasPrefix(f, "cmd/") || strings.HasPrefix(f, "internal/") {
			assert.NotContains(t, strings.ToLower(text), "database", "%s mentions a database", f)
			assert.NotContains(t, text, "数据库", "%s mentions a database", f)
		}
	}

	s, err := readStack(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "none", Cache: "none", Queue: "none", Profile: "hello"}, s)
	assert.Contains(t, readText(t, dir, ".drugox.yaml"), "\ndb: none\ncache: none\nqueue: none\nprofile: hello\n")

	gomod := readText(t, dir, "go.mod")
	assert.Equal(t, "module example.com/demo\n\ngo 1.27.0\n\ntoolchain go1.27.5\n\nrequire github.com/qq1060656096/drugox v0.1.0\n", gomod,
		"no database driver and no drugox tool: module new does not work in this project")
	// 没缩进、不是注释的行：配置的顶层段，.env.example 的变量
	topLevel := func(text string) []string {
		var lines []string
		for line := range strings.SplitSeq(text, "\n") {
			if line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "#") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	config := readText(t, dir, "config/config.yaml")
	assert.Equal(t, []string{"app:", "http:", "log:", "lang:"}, topLevel(config), "no database, cache or queue section")
	assert.Contains(t, config, "  name: demo\n")
	main := readText(t, dir, "cmd/app/main.go")
	assert.Contains(t, main, "\t\"example.com/demo/internal/module/hello\"\n")
	assert.Contains(t, main, "\t\t\thello.Module(),\n")
	assert.NotContains(t, main, "Migrations")
	assert.Contains(t, readText(t, dir, "internal/module/hello/handler.go"), `mlang.T(r.Context(), "Hi, {{.Name}}!"`)
	assert.Contains(t, readText(t, dir, "internal/module/hello/translations/zh-CN.toml"), "你好，{{.Name}}！")

	makefile := readText(t, dir, "Makefile")
	assert.Contains(t, makefile, "APP_NAME := demo\n")
	assert.Contains(t, makefile, "\nrun:\n")
	for _, target := range []string{"init", "migrate-status", "consumer", "up", "down", "module", "build-ops"} {
		assert.NotContains(t, makefile, "\n"+target+":", "make %s", target)
	}
	assert.Contains(t, readText(t, dir, "Dockerfile"), "CGO_ENABLED=0 go build")
	assert.Equal(t, []string{"APP_ENV=dev", "HTTP_ADDR=:8080"}, topLevel(readText(t, dir, ".env.example")))

	readme, readmeEn := readText(t, dir, "README.md"), readText(t, dir, "README.en.md")
	assert.Contains(t, readme, "# demo\n\n简体中文 | [English](README.en.md)\n")
	assert.Contains(t, readme, "profile `hello`")
	assert.Contains(t, readme, "## 示例\n")
	assert.Contains(t, readme, "要加带数据库的业务模块，用 `--profile empty` 或其他 profile 生成项目")
	assert.Contains(t, readmeEn, "# demo\n\n[简体中文](README.md) | English\n")
	assert.Contains(t, readmeEn, "the profile `hello`")
	assert.Contains(t, readmeEn, "## Example\n")
	assert.Contains(t, readmeEn, "generate a project from `--profile empty` or another profile")
	for _, text := range []string{readme, readmeEn} {
		assert.Contains(t, text, "curl -s 'localhost:8080/hello?name=World&lang=en'\n# {\"message\":\"Hi, World!\"}\n")
		assert.Contains(t, text, "curl -s 'localhost:8080/hello?name=World&lang=zh-CN'\n# {\"message\":\"你好，World！\"}\n")
		assert.NotContains(t, text, "{{")
		assert.NotContains(t, text, "make init")
	}
	assert.Contains(t, readText(t, dir, "AGENTS.md"), "# demo 开发约定\n")

	// 没有数据库，不能生成模块和迁移；module new 不先报版本不一致：项目的 go.mod 里没有 drugox 的 tool 指令
	for _, version := range []string{"v0.1.0", "v0.2.0"} {
		_, err = moduleNew(t, dir, moduleNewOptions{Name: "product"}, version)
		require.ErrorIs(t, err, errNoDatabase, version)
		assert.EqualError(t, err, "this project has no database (.drugox.yaml says db: none), and the modules that module new generates need one; "+
			"to add such modules, generate a project with drugox new --profile empty or another profile that has a database")
	}
	assert.NoDirExists(t, filepath.Join(dir, "internal/module/product"))
	var buf bytes.Buffer
	err = runMigrateNew(t.Context(), &buf, dir, migrateNewOptions{Module: "hello", Name: "create_greetings"}, time.Now())
	require.ErrorIs(t, err, errNoDatabase)
	assert.EqualError(t, err, "this project has no database (.drugox.yaml says db: none), so it has no migrations; "+
		"to use a database, generate a project with drugox new --profile empty or another profile that has one")
	assert.Empty(t, buf.String())
	assert.NoDirExists(t, filepath.Join(dir, "migrations"), "nothing is created")
	// 从命令行执行也一样
	t.Chdir(dir)
	_, err = run(t, "v0.1.0", "module", "new", "product")
	require.ErrorIs(t, err, errNoDatabase)
	_, err = run(t, "v0.1.0", "migrate", "new", "hello", "create_greetings", "--dry-run")
	require.ErrorIs(t, err, errNoDatabase)
}

// TestNewHelloDryRun 检查没有迁移目录的 profile 也能 --dry-run，列出的文件和真正生成的一样。
func TestNewHelloDryRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	args := []string{"new", dir, "--mod-path", "example.com/demo", "--profile", "hello"}
	out, err := run(t, "v0.1.0", append(args, "--dry-run")...)
	require.NoError(t, err)
	assert.NoDirExists(t, dir)
	assert.Contains(t, out, "Would generate project demo from profile hello: "+dir+" (module example.com/demo, drugox v0.1.0)\n"+
		"  capabilities: no database, cache or message queue\n")
	_, err = run(t, "v0.1.0", append(args, "--no-tidy")...)
	require.NoError(t, err)
	files := listFiles(t, dir)
	assert.Contains(t, out, fmt.Sprintf("Would create %d files:\n  %s\n", len(files), strings.Join(files, "\n  ")))
}

// TestNewWeComBot 检查 profile wecom-bot：有数据库队列、bot 模块、两个基础库和给 CLI 看的资料；
// 模块没有 HTTP 接口，“下一步”里不提 make run 和 :8080；能接着用 module new 加模块。
func TestNewWeComBot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--profile", "wecom-bot", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "Generated project demo from profile wecom-bot: "+dir+" (module example.com/demo, drugox v0.1.0)\n")
	assert.Contains(t, out, "\n  cd "+dir+"\n  cp .env.example .env\n  make init    # apply migrations, create topics and consumer groups; safe to repeat\n"+
		"  go run ./cmd/app --help   # list the commands of the app\n")
	for _, s := range []string{"make run", ":8080", "make up", "make module"} {
		assert.NotContains(t, out, s)
	}

	s, err := readStack(t.Context(), dir)
	require.NoError(t, err)
	assert.Equal(t, stack{DB: "sqlite", Cache: "none", Queue: "database", Profile: "wecom-bot"}, s)
	files := listFiles(t, dir)
	for _, f := range []string{
		"internal/infra/iagent/iagent.go", "internal/infra/iwecom/iwecom.go", "knowledge/library.md",
		"internal/module/bot/module.go", "internal/module/bot/entry/cmd.go", "internal/module/bot/entry/consumer.go", "internal/module/bot/service/bot.go",
	} {
		assert.Contains(t, files, f)
	}
	assert.Len(t, migrationFiles(t, dir, "queue"), 1)
	assert.Empty(t, migrationFiles(t, dir, "default"), "the bot has no tables")
	for _, f := range files {
		if !isText(f) {
			continue
		}
		text := readText(t, dir, f)
		for _, s := range []string{"drugox-project", "drugox_project", "drugox/templates", "//go:build drugox_", "placeholder", "drugox:if", "{{"} {
			assert.NotContains(t, text, s, "%s contains %q", f, s)
		}
	}

	config := readText(t, dir, "config/config.yaml")
	assert.Contains(t, config, "\nbot:\n")
	assert.Contains(t, config, "      - name: bot.question ")
	assert.Contains(t, config, "        partitions: 8 ")
	assert.Contains(t, config, "      poll_interval: 100ms ")
	assert.Contains(t, config, "      - group_id: bot.answerer ")
	assert.Contains(t, readText(t, dir, ".env.example"), "\nWECOM_BOT_ID=\nWECOM_BOT_SECRET=\n", "the values are left for the user to fill in")
	assert.Contains(t, readText(t, dir, "cmd/app/main.go"), "\t\t\tbot.Module(),\n")
	assert.Contains(t, readText(t, dir, "README.md"), "profile `wecom-bot`")
	assert.Contains(t, readText(t, dir, "README.en.md"), "the profile `wecom-bot`")

	_, err = moduleNew(t, dir, moduleNewOptions{Name: "product"}, "v0.1.0")
	require.NoError(t, err)
}

func TestNewModulePath(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // go.mod 的 module 行
	}{
		{name: "default from directory", want: "module my-shop\n"},
		{name: "long flag", args: []string{"--mod-path", "example.com/shop"}, want: "module example.com/shop\n"},
		{name: "short flag", args: []string{"-m", "example.com/shop"}, want: "module example.com/shop\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Chdir(t.TempDir()) // 目录用相对路径，默认的 module 路径才是 my-shop
			_, err := run(t, "v0.1.0", append([]string{"new", "my-shop", "--no-tidy"}, tt.args...)...)
			require.NoError(t, err)
			assert.True(t, strings.HasPrefix(readText(t, "my-shop", "go.mod"), tt.want))
		})
	}
}

func TestNewName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my-shop")
	_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/shop", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, readText(t, dir, "config/config.yaml"), "  name: my-shop")
	assert.Contains(t, readText(t, dir, "config/config.yaml"), "${CACHE_PREFIX:-my-shop}")

	dir = filepath.Join(t.TempDir(), "my-shop")
	_, err = run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/shop", "--name", "shop-api", "--db", "mysql", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, readText(t, dir, "Makefile"), "APP_NAME := shop-api\n")
	assert.Contains(t, readText(t, dir, ".env.example"), "/shop_api?", "the library name replaces hyphens")
}

func TestNewReplace(t *testing.T) {
	drugox := t.TempDir() // 假的本地 drugox 仓库，只需要有 go.mod
	require.NoError(t, os.WriteFile(filepath.Join(drugox, "go.mod"), []byte("module github.com/qq1060656096/drugox\n"), 0o644))

	tests := []struct {
		name    string
		version string // drugox 自己的版本
		args    []string
		want    string // go.mod 里 drugox 的版本
	}{
		{name: "devel", version: "(devel)", want: develVersion},
		{name: "dirty pseudo-version", version: "v0.0.0-20261210000000-abcdef123456+dirty", want: develVersion},
		{name: "release", version: "v0.1.0", want: "v0.1.0"},
		{name: "flag", version: "(devel)", args: []string{"--drugox-version", "v0.2.0"}, want: "v0.2.0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			args := append([]string{"new", dir, "--mod-path", "example.com/demo", "--replace", drugox, "--no-tidy"}, tt.args...)
			_, err := run(t, tt.version, args...)
			require.NoError(t, err)
			gomod := readText(t, dir, "go.mod")
			assert.Contains(t, gomod, "\nrequire github.com/qq1060656096/drugox "+tt.want+"\n")
			assert.Contains(t, gomod, "\nreplace github.com/qq1060656096/drugox => \""+drugox+"\"\n")
		})
	}
}

func TestNewErrors(t *testing.T) {
	drugox := t.TempDir() // 没有 go.mod，不能用作 --replace

	tests := []struct {
		name    string
		version string
		args    []string // new <目录> 之后的参数
		wantErr string
		target  error
	}{
		{name: "devel without replace", version: "(devel)", args: []string{"--mod-path", "example.com/demo"}, target: errDevelVersion},
		{name: "invalid drugox version", version: "(devel)", args: []string{"--mod-path", "example.com/demo", "--drugox-version", "0.1.0"}, wantErr: "invalid --drugox-version"},
		{name: "unknown profile", version: "v0.1.0", args: []string{"--profile", "nope"}, target: errUnknownProfile},
		{name: "invalid db", version: "v0.1.0", args: []string{"--db", "mariadb"}, wantErr: `invalid --db "mariadb", available: sqlite, mysql, postgres, sqlserver, oracle`},
		{name: "profile conflict", version: "v0.1.0", args: []string{"--profile", "queue", "--queue", "none"}, wantErr: "needs a message queue"},
		{name: "invalid name", version: "v0.1.0", args: []string{"--mod-path", "example.com/demo", "--name", "My App"}, wantErr: "invalid project name"},
		{name: "module from absolute directory", version: "v0.1.0", wantErr: "set it with --mod-path"},
		{name: "invalid module", version: "v0.1.0", args: []string{"--mod-path", "example.com//demo"}, wantErr: "invalid module path"},
		{name: "replace without go.mod", version: "v0.1.0", args: []string{"--mod-path", "example.com/demo", "--replace", drugox}, wantErr: "no go.mod"},
		{name: "unknown built-in command", version: "v0.1.0", args: []string{"--commands", "job,cron"}, target: errInvalidCommands},
		{name: "commands and no commands", version: "v0.1.0", args: []string{"--commands", "job", "--no-commands"}, target: errInvalidCommands},
		{name: "commands with a profile that has modules", version: "v0.1.0", args: []string{"--no-commands", "--profile", "lite"}, target: errInvalidCommands},
		{name: "empty commands", version: "v0.1.0", args: []string{"--commands", ""}, target: errInvalidCommands},
		{name: "hello with a database", version: "v0.1.0", args: []string{"--profile", "hello", "--db", "mysql"}, target: errNoStack},
		{name: "hello with a cache", version: "v0.1.0", args: []string{"--profile", "hello", "--cache", "memory"}, target: errNoStack},
		{name: "hello with a queue", version: "v0.1.0", args: []string{"--profile", "hello", "--queue", "database"}, target: errNoStack},
		{name: "hello with commands", version: "v0.1.0", args: []string{"--profile", "hello", "--commands", "serve"}, target: errInvalidCommands},
		{name: "hello without commands", version: "v0.1.0", args: []string{"--profile", "hello", "--no-commands"}, target: errInvalidCommands},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			_, err := run(t, tt.version, append([]string{"new", dir}, tt.args...)...)
			if tt.target != nil {
				require.ErrorIs(t, err, tt.target)
			} else {
				require.ErrorContains(t, err, tt.wantErr)
			}
			assert.NoDirExists(t, dir, "nothing is generated")
		})
	}
}

// TestNewInvalidDirName 检查目录名既不能做项目名、也不能做 module 路径时，两个错误一起报。
func TestNewInvalidDirName(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文站点")
	_, err := run(t, "v0.1.0", "new", dir)
	require.ErrorContains(t, err, `invalid project name "中文站点"`)
	require.ErrorContains(t, err, "invalid module path")
	assert.NoDirExists(t, dir, "nothing is generated")
}

func TestNewNotEmpty(t *testing.T) {
	dir := t.TempDir()
	keep := filepath.Join(dir, "README.md")
	require.NoError(t, os.WriteFile(keep, []byte("mine"), 0o644))

	_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy")
	require.ErrorIs(t, err, errNotEmpty)
	assert.Equal(t, []string{"README.md"}, listFiles(t, dir), "no file is written")
	assert.Equal(t, "mine", readText(t, dir, "README.md"))
}

func TestNewEmptyDir(t *testing.T) {
	dir := t.TempDir() // 已存在的空目录可以用
	_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--name", "demo", "--no-tidy")
	require.NoError(t, err)
	assert.FileExists(t, filepath.Join(dir, "go.mod"))
}

func TestNewTargetIsFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "demo")
	require.NoError(t, os.WriteFile(file, []byte("mine"), 0o644))

	_, err := run(t, "v0.1.0", "new", file, "--mod-path", "example.com/demo", "--no-tidy")
	require.Error(t, err)
	assert.NotErrorIs(t, err, errNotEmpty)
	data, err := os.ReadFile(file)
	require.NoError(t, err)
	assert.Equal(t, "mine", string(data))
}

func TestNewTidy(t *testing.T) {
	t.Run("go not found", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "demo")
		t.Setenv("PATH", "")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo")
		require.NoError(t, err, "a missing go command is not an error")
		assert.Contains(t, out, "go command not found; install Go and run go mod tidy in "+dir+"\n")
		assert.Contains(t, out, "Next steps:", "the notes are still printed")
		assert.FileExists(t, filepath.Join(dir, "go.mod"))
	})
	t.Run("tidy fails", func(t *testing.T) {
		// 离线时下载不了依赖，go mod tidy 失败
		offlineGo(t)
		dir := filepath.Join(t.TempDir(), "demo")
		out, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo")
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.ErrorContains(t, err, "project generated in "+dir+", but go mod tidy failed: ")
		assert.Contains(t, out, "Running go mod tidy")
		assert.NotContains(t, out, "Next steps:")
		assert.FileExists(t, filepath.Join(dir, "go.mod"), "the generated project is kept")
	})
}

func TestTidy(t *testing.T) {
	// writeGoMod 新建一个目录，写入内容为 gomod 的 go.mod，返回目录。
	writeGoMod := func(t *testing.T, gomod string) string {
		t.Helper()
		dir := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644))
		return dir
	}

	t.Run("go not found", func(t *testing.T) {
		dir := writeGoMod(t, "module example.com/empty\n")
		t.Setenv("PATH", "")
		var out, errOut bytes.Buffer
		require.NoError(t, tidy(t.Context(), &out, &errOut, dir))
		assert.Equal(t, "go command not found; install Go and run go mod tidy in "+dir+"\n", out.String())
	})
	t.Run("ok", func(t *testing.T) {
		offlineGo(t)
		dir := writeGoMod(t, "module example.com/empty\n\ngo 1.21\n")
		var out, errOut bytes.Buffer
		require.NoError(t, tidy(t.Context(), &out, &errOut, dir), errOut.String())
		assert.Contains(t, out.String(), "Running go mod tidy")
	})
	t.Run("fails", func(t *testing.T) {
		offlineGo(t)
		dir := writeGoMod(t, "this is not a go.mod\n")
		var out, errOut bytes.Buffer
		err := tidy(t.Context(), &out, &errOut, dir)
		var exitErr *exec.ExitError
		require.ErrorAs(t, err, &exitErr)
		assert.ErrorContains(t, err, "go mod tidy failed: ")
		assert.Contains(t, errOut.String(), "go.mod", "the output of go goes to errOut")
	})
}

func TestResolveVersion(t *testing.T) {
	tests := []struct {
		name    string
		flag    string
		build   string
		replace string
		want    string
		wantErr bool
	}{
		{name: "flag wins", flag: "v0.2.0", build: "v0.1.0", want: "v0.2.0"},
		{name: "release build", build: "v0.1.0", want: "v0.1.0"},
		{name: "release build with replace", build: "v0.1.0", replace: "/src/drugox", want: "v0.1.0"},
		{name: "pseudo-version", build: "v0.0.0-20261210000000-abcdef123456", want: "v0.0.0-20261210000000-abcdef123456"},
		{name: "devel with replace", build: "(devel)", replace: "/src/drugox", want: develVersion},
		{name: "dirty with replace", build: "v0.1.1-0.20261210000000-abcdef123456+dirty", replace: "/src/drugox", want: develVersion},
		{name: "devel", build: "(devel)", wantErr: true},
		{name: "dirty", build: "v0.1.1-0.20261210000000-abcdef123456+dirty", wantErr: true},
		{name: "empty", wantErr: true},
		{name: "invalid flag", flag: "latest", build: "v0.1.0", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := resolveVersion(t.Context(), tt.flag, tt.build, tt.replace)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestRenderGoMod(t *testing.T) {
	tmpl := []byte("module {{.ModulePath}}\n\nrequire github.com/qq1060656096/drugox {{.DrugoxVersion}}\n")
	data := projectData{ModulePath: "example.com/demo", DrugoxVersion: "v0.1.0"}
	got, err := renderGoMod(tmpl, data, "")
	require.NoError(t, err)
	assert.Equal(t, "module example.com/demo\n\nrequire github.com/qq1060656096/drugox v0.1.0\n", string(got))
	got, err = renderGoMod(tmpl, data, "/src/my drugox")
	require.NoError(t, err)
	assert.True(t, strings.HasSuffix(string(got), "\nreplace github.com/qq1060656096/drugox => \"/src/my drugox\"\n"), string(got))
	_, err = renderGoMod([]byte("module {{.Path}}\n"), data, "")
	require.Error(t, err, "unknown field")
}

func TestIsText(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"cmd/app/main.go", true},
		{"config/config.yaml", true},
		{"docker-compose.yml", true},
		{".air.toml", true},
		{"translations/zh-CN.toml", true},
		{"AGENTS.md", true},
		{"migrations/default/000001_20261210_x.sql", true},
		{"Makefile", true},
		{"Dockerfile", true},
		{".env.example", true},
		{".gitignore", true},
		{".dockerignore", true},
		{"static/logo.png", false},
		{"go.mod.tmpl", true},
		{"README.md.tmpl", true},
		{".env", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, isText(tt.name))
		})
	}
}

// TestNewDryRun 检查 --dry-run 不建目录，列出的文件和真正生成的一样；目录不为空时照样报错。
func TestNewDryRun(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	args := []string{"new", dir, "--mod-path", "example.com/demo", "--queue", "kafka", "--profile", "lite"}
	out, err := run(t, "v0.1.0", append(args, "--dry-run")...)
	require.NoError(t, err)
	assert.NoDirExists(t, dir)
	assert.Contains(t, out, "Would generate project demo from profile lite: "+dir+" (module example.com/demo, drugox v0.1.0)\n"+
		"  capabilities: --db sqlite --cache none --queue kafka\n")
	assert.Contains(t, out, "Would run go mod tidy in "+dir)
	assert.NotContains(t, out, "Next steps")

	_, err = run(t, "v0.1.0", append(args, "--no-tidy")...)
	require.NoError(t, err)
	files := listFiles(t, dir)
	assert.Contains(t, out, fmt.Sprintf("Would create %d files:\n  %s\n", len(files), strings.Join(files, "\n  ")),
		"the listed files are the generated ones")

	_, err = run(t, "v0.1.0", append(args, "--dry-run")...)
	require.ErrorIs(t, err, errNotEmpty, "the checks still run")
}

func TestShellQuote(t *testing.T) {
	tests := map[string]string{
		"demo":                "demo",
		"./a/b-c_d.e":         "./a/b-c_d.e",
		"中文站点":                "中文站点",
		"my shop":             "'my shop'",
		"it's":                `'it'\''s'`,
		"a$b":                 "'a$b'",
		"/tmp/x (copy)":       "'/tmp/x (copy)'",
		"":                    "''",
		"C:/Users/me/project": "C:/Users/me/project",
	}
	for in, want := range tests {
		assert.Equal(t, want, shellQuote(in), in)
	}
}

func TestNewQuotesDirInNextSteps(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "my shop")
	out, err := run(t, "v0.1.0", "new", dir, "--name", "my_shop", "--mod-path", "example.com/shop", "--no-tidy")
	require.NoError(t, err)
	assert.Contains(t, out, "\n  cd '"+dir+"'\n", "the directory can be pasted into a shell")
}

// TestNewNextStepsLanguage 检查生成后的提示按命令行的语言指向 README：英文指向 README.en.md，
// 并说明应用默认用中文回复；中文指向 README.md，不再提应用的语言。
func TestNewNextStepsLanguage(t *testing.T) {
	for _, tt := range []struct {
		lang, readme string
		appLang      bool
	}{
		{lang: "en", readme: "README.en.md describes the project", appLang: true},
		{lang: "zh-CN", readme: "README.md 介绍了项目"},
	} {
		t.Run(tt.lang, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "demo")
			out, _, code := execCLI(t, testLangEnv(t, nil), "--lang", tt.lang, "new", dir, "--mod-path", "example.com/demo", "--no-tidy")
			require.Equal(t, 0, code)
			assert.Contains(t, out, tt.readme)
			assert.Equal(t, tt.appLang, strings.Contains(out, "lang.default_language"))
		})
	}
}
