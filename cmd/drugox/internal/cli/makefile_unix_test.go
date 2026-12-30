//go:build unix

package cli

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// runMake 在项目目录 dir 里执行 make args，返回它的输出。tools 是代替同名命令（如 go、docker）的 shell 脚本，
// 不真的下载、编译；env 是另外加的环境变量。没装 make 时跳过测试。
func runMake(t *testing.T, dir string, tools map[string]string, env []string, args ...string) (string, error) {
	t.Helper()
	bin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not installed")
	}
	path := os.Getenv("PATH")
	if len(tools) > 0 {
		fake := t.TempDir()
		for name, script := range tools {
			require.NoError(t, os.WriteFile(filepath.Join(fake, name), []byte("#!/bin/sh\n"+script), 0o755))
		}
		path = fake + string(filepath.ListSeparator) + path
	}
	cmd := exec.CommandContext(t.Context(), bin, args...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), "PATH="+path), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// TestMakefileToolsPathWithSpaces 检查项目路径带空格时 make run、make lint 也能把工具装到项目的 ./bin 再运行它。
func TestMakefileToolsPathWithSpaces(t *testing.T) {
	// 代替 go install：在 GOBIN 里放同名的脚本，脚本打印自己收到的参数
	tools := map[string]string{"go": `name=${2##*/}; name=${name%%@*}
mkdir -p "$GOBIN"
printf '#!/bin/sh\necho "ran '"$name"' $*"\n' > "$GOBIN/$name"
chmod +x "$GOBIN/$name"
`}
	for _, p := range []string{"empty", "hello"} {
		t.Run(p, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "my projects", "demo")
			_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy", "--profile", p)
			require.NoError(t, err)
			for range 2 { // 第二次不再安装，直接运行
				out, err := runMake(t, dir, tools, nil, "run")
				require.NoError(t, err, out)
				assert.Contains(t, out, "ran air -c .air.toml\n")
				out, err = runMake(t, dir, tools, nil, "lint")
				require.NoError(t, err, out)
				assert.Contains(t, out, "ran golangci-lint run ./...\n")
			}
			assert.FileExists(t, filepath.Join(dir, "bin", "air"))
			assert.FileExists(t, filepath.Join(dir, "bin", "golangci-lint"))
		})
	}
}

// TestMakefileTestDSN 检查 make test 给连数据库的测试的连接串：端口跟着 .env（没有时用默认的），
// 已经设置的同名环境变量优先，设成空也算设置了。
func TestMakefileTestDSN(t *testing.T) {
	// 代替 go test：打印收到的连接串
	tools := map[string]string{"go": `for v in MYSQL POSTGRES SQLSERVER ORACLE; do eval "echo dsn=\"\$IDB_TEST_${v}_DSN\""; done | grep . `}
	tests := []struct {
		name, db, dotEnv string // dotEnv 为空时没有 .env
		env              []string
		want             string
	}{
		{"mysql without .env", "mysql", "", nil, "root:drugox@tcp(127.0.0.1:13306)/?parseTime=true"},
		{"mysql", "mysql", "MYSQL_PORT=23306\n", nil, "root:drugox@tcp(127.0.0.1:23306)/?parseTime=true"},
		{"postgres", "postgres", "POSTGRES_PORT=25432\n", nil, "postgres://postgres:drugox@127.0.0.1:25432/postgres?sslmode=disable"},
		{"sqlserver", "sqlserver", "MSSQL_PORT=21433\n", nil, "sqlserver://sa:Drugox_2026@127.0.0.1:21433?encrypt=disable"},
		{"oracle", "oracle", "ORACLE_PORT=21521\n", nil, "oracle://system:drugox@127.0.0.1:21521/FREEPDB1"},
		{"commented out", "mysql", "# MYSQL_PORT=23306\n", nil, "root:drugox@tcp(127.0.0.1:13306)/?parseTime=true"},
		{"quoted, the last one wins", "mysql", "MYSQL_PORT=1\nMYSQL_PORT = \"23306\" # taken\r\n", nil, "root:drugox@tcp(127.0.0.1:23306)/?parseTime=true"},
		{"not a port", "mysql", "MYSQL_PORT=$(shell echo 1)\n", nil, "root:drugox@tcp(127.0.0.1:13306)/?parseTime=true"},
		{"port from the environment", "mysql", "MYSQL_PORT=23306\n", []string{"MYSQL_PORT=33306"}, "root:drugox@tcp(127.0.0.1:33306)/?parseTime=true"},
		{"explicit DSN", "mysql", "MYSQL_PORT=23306\n", []string{"IDB_TEST_MYSQL_DSN=root:x@tcp(db:1)/"}, "root:x@tcp(db:1)/"},
		{"explicitly empty", "mysql", "MYSQL_PORT=23306\n", []string{"IDB_TEST_MYSQL_DSN="}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, name := range []string{"IDB_TEST_MYSQL_DSN", "IDB_TEST_POSTGRES_DSN", "IDB_TEST_SQLSERVER_DSN", "IDB_TEST_ORACLE_DSN", "MYSQL_PORT", "POSTGRES_PORT", "MSSQL_PORT", "ORACLE_PORT"} {
				t.Setenv(name, "") // 测试结束时恢复
				require.NoError(t, os.Unsetenv(name))
			}
			dir := newProject(t, "--db", tt.db)
			if tt.dotEnv != "" {
				writeText(t, dir, ".env", tt.dotEnv)
			}
			out, err := runMake(t, dir, tools, tt.env, "test")
			require.NoError(t, err, out)
			assert.Contains(t, out, "dsn="+tt.want+"\n")
			if tt.want == "" {
				assert.NotContains(t, out, "dsn=r")
			}
		})
	}
}

// TestMakefileFmtSkipsVendor 检查 make fmt、make fmt-check 只管项目自己的代码：go mod vendor 放进来的不检查、不改。
func TestMakefileFmtSkipsVendor(t *testing.T) {
	if _, err := exec.LookPath("gofmt"); err != nil {
		t.Skip("gofmt is not installed")
	}
	const messy = "package x\nvar  A   = 1\n"
	for _, p := range []string{"empty", "hello"} {
		t.Run(p, func(t *testing.T) {
			dir := newProject(t, "--profile", p)
			const vendored, own = "vendor/example.com/x/x.go", "internal/my pkg/x.go"
			writeText(t, dir, vendored, messy)
			out, err := runMake(t, dir, nil, nil, "fmt-check")
			require.NoError(t, err, out)

			writeText(t, dir, own, messy)
			out, err = runMake(t, dir, nil, nil, "fmt-check")
			require.Error(t, err)
			assert.Contains(t, out, "These files need gofmt:\n./"+own+"\n")
			assert.NotContains(t, out, "vendor")

			out, err = runMake(t, dir, nil, nil, "fmt")
			require.NoError(t, err, out)
			assert.Equal(t, "package x\n\nvar A = 1\n", readText(t, dir, own))
			assert.Equal(t, messy, readText(t, dir, vendored), "vendored code stays as it is")
			out, err = runMake(t, dir, nil, nil, "fmt-check")
			require.NoError(t, err, out)
		})
	}
}

// TestMakefileDockerBuild 检查 make docker-build 把本机的 Go 模块代理和项目的版本传给 docker build，Dockerfile 声明并
// 使用了它们：没声明的 --build-arg 不起作用。访问不了默认代理的机器会构建不了镜像，镜像里的程序会说不出自己的版本。
func TestMakefileDockerBuild(t *testing.T) {
	tools := map[string]string{
		"go":     `[ "$*" = "env GOPROXY" ] && echo "${GOPROXY:-https://proxy.example.com,direct}"`,
		"docker": `for arg in "$@"; do echo "arg=$arg"; done`,
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	for _, p := range profiles {
		t.Run(p.Name, func(t *testing.T) {
			t.Setenv("GOPROXY", "")
			t.Setenv("VERSION", "")
			dir := newProject(t, "--profile", p.Name)
			out, err := runMake(t, dir, tools, nil, "docker-build")
			require.NoError(t, err, out)
			assert.Contains(t, out, "arg=build\narg=--build-arg\narg=GOPROXY=https://proxy.example.com,direct\n")
			out, err = runMake(t, dir, tools, nil, "docker-build", "GOPROXY=https://other.example.com")
			require.NoError(t, err, out)
			assert.Contains(t, out, "arg=GOPROXY=https://other.example.com\n", "the proxy can be given on the command line")
			assert.Contains(t, out, "arg=--build-arg\narg=VERSION=\narg=-t\n", "not a git repository")

			git := func(args ...string) {
				cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "-c", "tag.gpgsign=false"}, args...)...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				require.NoError(t, err, string(out))
			}
			git("init", "-q")
			git("add", ".")
			git("commit", "-q", "-m", "init")
			git("tag", "v1.2.0")
			out, err = runMake(t, dir, tools, nil, "docker-build")
			require.NoError(t, err, out)
			assert.Contains(t, out, "arg=VERSION=v1.2.0\n")
			writeText(t, dir, "go.mod", readText(t, dir, "go.mod")+"\n")
			out, err = runMake(t, dir, tools, nil, "docker-build")
			require.NoError(t, err, out)
			assert.Contains(t, out, "arg=VERSION=v1.2.0-dirty\n", "changes that are not committed are visible")
			out, err = runMake(t, dir, tools, nil, "docker-build", "VERSION=v1.3.0")
			require.NoError(t, err, out)
			assert.Contains(t, out, "arg=VERSION=v1.3.0\n", "the version can be given on the command line")

			dockerfile := readText(t, dir, "Dockerfile")
			assert.Regexp(t, `(?m)^ARG GOPROXY\nRUN go mod download$`, dockerfile)
			assert.Regexp(t, `(?m)^ARG GOPROXY\nARG GOSUMDB\nRUN go install github\.com/air-verse/air@`, dockerfile)
			assert.Regexp(t, `(?m)^ARG VERSION\nRUN CGO_ENABLED=[01] go build .*\$\{VERSION\}`, dockerfile)
		})
	}
}
