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

// runMake 在项目目录 dir 里执行 make args，返回它的输出。goScript 不为空时用这个 shell 脚本代替 go 命令，
// 不真的下载、编译；env 是另外加的环境变量。没装 make 时跳过测试。
func runMake(t *testing.T, dir, goScript string, env []string, args ...string) (string, error) {
	t.Helper()
	bin, err := exec.LookPath("make")
	if err != nil {
		t.Skip("make is not installed")
	}
	path := os.Getenv("PATH")
	if goScript != "" {
		fake := t.TempDir()
		require.NoError(t, os.WriteFile(filepath.Join(fake, "go"), []byte("#!/bin/sh\n"+goScript), 0o755))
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
	const install = `name=${2##*/}; name=${name%%@*}
mkdir -p "$GOBIN"
printf '#!/bin/sh\necho "ran '"$name"' $*"\n' > "$GOBIN/$name"
chmod +x "$GOBIN/$name"
`
	for _, p := range []string{"empty", "hello"} {
		t.Run(p, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "my projects", "demo")
			_, err := run(t, "v0.1.0", "new", dir, "--mod-path", "example.com/demo", "--no-tidy", "--profile", p)
			require.NoError(t, err)
			for range 2 { // 第二次不再安装，直接运行
				out, err := runMake(t, dir, install, nil, "run")
				require.NoError(t, err, out)
				assert.Contains(t, out, "ran air -c .air.toml\n")
				out, err = runMake(t, dir, install, nil, "lint")
				require.NoError(t, err, out)
				assert.Contains(t, out, "ran golangci-lint run ./...\n")
			}
			assert.FileExists(t, filepath.Join(dir, "bin", "air"))
			assert.FileExists(t, filepath.Join(dir, "bin", "golangci-lint"))
		})
	}
}
