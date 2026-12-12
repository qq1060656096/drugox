package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mainArgsEnv 非空时，TestMainExitCode 在子进程里用它（空格分隔）作为命令行参数调用 main。
const mainArgsEnv = "DRUGOX_TEST_MAIN_ARGS"

// TestMainExitCode 检查 main 把命令行参数交给 cli.Run，输出写到标准输出、标准错误，并以返回值作为退出码。
// main 总会调用 os.Exit，所以重新执行测试程序，在子进程里调用 main。
func TestMainExitCode(t *testing.T) {
	if args := os.Getenv(mainArgsEnv); args != "" {
		os.Args = append([]string{"drugox"}, strings.Fields(args)...)
		main()
		return // 不会走到这里：main 总会退出
	}

	tests := []struct {
		name   string
		args   string
		code   int
		stdout string
		stderr string
	}{
		{name: "success", args: "version", code: 0, stdout: "drugox "},
		{name: "error", args: "nope", code: 1, stderr: `Error: unknown command "nope" for "drugox"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestMainExitCode$")
			// 语言固定为英语；用户配置目录指向临时目录，不读用户自己用 drugox lang set 保存的语言
			cmd.Env = append(os.Environ(), mainArgsEnv+"="+tt.args, "DRUGOX_LANG=en", "XDG_CONFIG_HOME="+t.TempDir())
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()

			code := 0
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				code = exitErr.ExitCode()
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.code, code, "exit code, stderr: %s", stderr.String())
			if tt.stdout != "" {
				assert.True(t, strings.HasPrefix(stdout.String(), tt.stdout), "stdout: %s", stdout.String())
			}
			if tt.stderr != "" {
				assert.Contains(t, stderr.String(), tt.stderr)
			}
		})
	}
}
