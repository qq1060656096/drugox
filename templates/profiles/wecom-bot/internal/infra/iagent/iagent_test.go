package iagent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestNew 检查不对的配置在创建时就报错，错误说清是哪一项。
func TestNew(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file")
	require.NoError(t, os.WriteFile(file, nil, 0o600))
	command := []string{"codex", "exec", "-"}

	for _, tc := range []struct {
		name    string
		cfg     Config
		wantErr string // 空表示不出错
	}{
		{"valid", Config{Command: command, Dir: dir, Timeout: time.Minute}, ""},
		{"no command", Config{Dir: dir, Timeout: time.Minute}, "iagent: command is empty"},
		{"blank command name", Config{Command: []string{"", "exec"}, Dir: dir, Timeout: time.Minute}, "iagent: command is empty"},
		{"zero timeout", Config{Command: command, Dir: dir}, "iagent: timeout must be greater than 0"},
		{"negative timeout", Config{Command: command, Dir: dir, Timeout: -time.Second}, "iagent: timeout must be greater than 0"},
		{"no dir", Config{Command: command, Timeout: time.Minute}, "iagent: dir is empty"},
		{"missing dir", Config{Command: command, Dir: filepath.Join(dir, "missing"), Timeout: time.Minute}, "iagent: dir: "},
		{"dir is a file", Config{Command: command, Dir: file, Timeout: time.Minute}, "is not a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := New(tc.cfg)
			if tc.wantErr == "" {
				require.NoError(t, err)
				require.NotNil(t, r)
				return
			}
			require.ErrorContains(t, err, tc.wantErr)
		})
	}
}

// TestCheck 检查命令找得到时不报错，找不到时说清是哪个命令、在配置的哪一项。
func TestCheck(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		require.NoError(t, newRunner(t, "echo").Check())
	})
	t.Run("not found", func(t *testing.T) {
		r := newRunner(t, "echo", func(c *Config) { c.Command = []string{"iagent-no-such-cli", "exec"} })
		err := r.Check()
		require.ErrorIs(t, err, exec.ErrNotFound)
		require.ErrorContains(t, err, `"iagent-no-such-cli"`)
		require.ErrorContains(t, err, "bot.agent.command")

		_, err = r.Run(t.Context(), "question")
		require.ErrorIs(t, err, exec.ErrNotFound)
	})
}

// TestRelativeCommand 检查相对路径的命令以创建 Runner 时的目录为准，不是 CLI 的工作目录，也不是执行时的目录。
func TestRelativeCommand(t *testing.T) {
	exe, err := os.Executable()
	require.NoError(t, err)
	bin := t.TempDir()
	if err := os.Symlink(exe, filepath.Join(bin, "agent")); err != nil {
		t.Skipf("cannot create a symlink: %v", err)
	}

	t.Chdir(bin)
	command := []string{"./agent", "exec"}
	r := newRunner(t, "echo", func(c *Config) { c.Command = command })
	t.Chdir(t.TempDir())
	require.NoError(t, r.Check())
	answer, err := r.Run(t.Context(), "question")
	require.NoError(t, err)
	require.Equal(t, "question", answer)
	require.Equal(t, []string{"./agent", "exec"}, command, "the caller's slice must not change")
}

// TestRunAnswer 检查正常回答：提示原样传到，回答是去掉首尾空白的标准输出，标准错误不混进来。
func TestRunAnswer(t *testing.T) {
	t.Run("prompt arrives unchanged", func(t *testing.T) {
		for _, tc := range []struct{ name, prompt string }{
			{"chinese with several lines", "要求：简短回答\n\n问题：\n最多借几本书？\t“三本”吗"},
			{"starts with a hyphen", "--help"},
			{"shell characters", "$(whoami) `id` $HOME; echo 'x' \"y\" | cat"},
			{"larger than a pipe buffer", strings.Repeat("问", 100_000)},
		} {
			t.Run(tc.name, func(t *testing.T) {
				answer, err := newRunner(t, "echo").Run(t.Context(), tc.prompt)
				require.NoError(t, err)
				require.Equal(t, tc.prompt, answer)
			})
		}
	})
	t.Run("prompt is never an argument", func(t *testing.T) {
		answer, err := newRunner(t, "args").Run(t.Context(), "--help")
		require.NoError(t, err)
		require.Equal(t, `["exec" "-"]`, answer)
	})
	t.Run("cli does not read the prompt", func(t *testing.T) {
		answer, err := newRunner(t, "ignore-prompt").Run(t.Context(), strings.Repeat("问", 100_000))
		require.NoError(t, err)
		require.Equal(t, "answer", answer)
	})
	t.Run("cli runs in dir", func(t *testing.T) {
		r := newRunner(t, "file")
		require.NoError(t, os.WriteFile(filepath.Join(r.cfg.Dir, "fact.md"), []byte("最多借 5 本"), 0o600))
		answer, err := r.Run(t.Context(), "question")
		require.NoError(t, err)
		require.Equal(t, "最多借 5 本", answer)
	})
	t.Run("child of the cli keeps stdout open", func(t *testing.T) {
		r := newRunner(t, "orphan")
		r.waitDelay = 500 * time.Millisecond
		answer, err := r.Run(t.Context(), "question")
		require.NoError(t, err)
		require.Equal(t, "answer", answer)
	})
	t.Run("several at the same time", func(t *testing.T) {
		r := newRunner(t, "echo")
		var wg sync.WaitGroup
		for i := range 4 {
			wg.Go(func() {
				prompt := fmt.Sprintf("question %d", i)
				answer, err := r.Run(t.Context(), prompt)
				assert.NoError(t, err)
				assert.Equal(t, prompt, answer)
			})
		}
		wg.Wait()
	})
}

// TestRunHugeOutput 检查标准输出超过上限时只留前面的，CLI 能写完正常退出，不会卡住，也不会留下半个字符。
func TestRunHugeOutput(t *testing.T) {
	answer, err := newRunner(t, "huge").Run(t.Context(), "question")
	require.NoError(t, err)
	require.True(t, utf8.ValidString(answer))
	const size = len("答")
	require.Equal(t, maxStdout/size*size, len(answer))
	require.Empty(t, strings.Trim(answer, "答"))
}

// TestRunEnv 检查 DropEnv 里的环境变量 CLI 看不到，名字相近的不受影响，PWD 是 CLI 的工作目录。
func TestRunEnv(t *testing.T) {
	t.Setenv("IAGENT_TEST_SECRET", "s3cret")
	t.Setenv("IAGENT_TEST_SECRET_HINT", "a=b")
	r := newRunner(t, "env", func(c *Config) { c.DropEnv = []string{"IAGENT_TEST_SECRET", "IAGENT_TEST_NOT_SET"} })
	answer, err := r.Run(t.Context(), "question")
	require.NoError(t, err)
	lines := strings.Split(answer, "\n")
	require.Len(t, lines, 3)
	require.Equal(t, "IAGENT_TEST_SECRET=unset", lines[0])
	require.Equal(t, "IAGENT_TEST_SECRET_HINT=a=b", lines[1])
	if runtime.GOOS != "windows" { // Windows 不用 PWD
		require.Equal(t, "PWD="+r.cfg.Dir, lines[2])
	}
}

// TestRunFailed 检查 CLI 出错时返回能认出来的错误，标准输出的内容不会当成回答，也不在错误信息里。
func TestRunFailed(t *testing.T) {
	t.Run("exit code is not 0", func(t *testing.T) {
		answer, err := newRunner(t, "fail").Run(t.Context(), "question")
		require.Empty(t, answer)
		var exit *ExitError
		require.ErrorAs(t, err, &exit)
		require.Equal(t, ExitError{Code: 1, Stderr: "login required", StdoutBytes: len("Not logged in")}, *exit)
		require.EqualError(t, err, "iagent: exit code 1, 13 bytes on stdout: login required")
	})
	t.Run("only the end of a long stderr is kept", func(t *testing.T) {
		_, err := newRunner(t, "fail-noisy").Run(t.Context(), "question")
		var exit *ExitError
		require.ErrorAs(t, err, &exit)
		require.Equal(t, 2, exit.Code)
		require.LessOrEqual(t, len(exit.Stderr), maxStderr)
		require.Greater(t, len(exit.Stderr), maxStderr-2*utf8.UTFMax)
		require.True(t, utf8.ValidString(exit.Stderr))
		require.True(t, strings.HasSuffix(exit.Stderr, "错last line"), "got %q", exit.Stderr)
	})
	t.Run("no output", func(t *testing.T) {
		answer, err := newRunner(t, "blank").Run(t.Context(), "question")
		require.Empty(t, answer)
		require.ErrorIs(t, err, ErrEmpty)
	})
}

// TestRunTimeout 检查超过 Timeout 返回 ErrTimeout，并且进程真的结束了。
func TestRunTimeout(t *testing.T) {
	// 要等假 CLI 启动好才超时，才看得出是超时结束了它。机器慢时可能来不及，就把超时加倍再试
	for timeout := 250 * time.Millisecond; ; timeout *= 2 {
		require.Less(t, timeout, time.Minute, "the fake cli never started in time")
		r := newRunner(t, "hang", func(c *Config) { c.Timeout = timeout })
		answer, err := r.Run(t.Context(), "question")
		require.Empty(t, answer)
		require.ErrorIs(t, err, ErrTimeout)
		require.NotErrorIs(t, err, context.DeadlineExceeded, "must differ from the caller's deadline")
		if pid, ok := startedPID(r); ok {
			requireGone(t, pid)
			return
		}
	}
}

// TestRunContext 检查调用方的 ctx 取消或到期时，返回 ctx 的错误而不是 ErrTimeout，并且进程真的结束了。
func TestRunContext(t *testing.T) {
	// cancelRunning 等 r 的假 CLI 启动好以后取消 ctx，返回 Run 的错误
	cancelRunning := func(t *testing.T, r *Runner) error {
		t.Helper()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			answer, err := r.Run(ctx, "question")
			assert.Empty(t, answer)
			done <- err
		}()
		require.Eventually(t, func() bool { _, ok := startedPID(r); return ok }, 30*time.Second, 10*time.Millisecond,
			"the fake cli did not start")
		cancel()
		err := <-done
		pid, _ := startedPID(r)
		requireGone(t, pid)
		return err
	}

	t.Run("canceled while running", func(t *testing.T) {
		err := cancelRunning(t, newRunner(t, "hang"))
		require.ErrorIs(t, err, context.Canceled)
		require.NotErrorIs(t, err, ErrTimeout)
	})
	t.Run("cli exits with 0 on SIGTERM", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("windows has no SIGTERM")
		}
		r := newRunner(t, "graceful")
		require.ErrorIs(t, cancelRunning(t, r), context.Canceled)
		require.FileExists(t, filepath.Join(r.cfg.Dir, terminatedFile), "SIGTERM must come before the kill")
	})
	t.Run("cli ignores SIGTERM", func(t *testing.T) {
		r := newRunner(t, "stubborn")
		r.waitDelay = 100 * time.Millisecond
		require.ErrorIs(t, cancelRunning(t, r), context.Canceled)
	})
	t.Run("child of a killed cli keeps stdout open", func(t *testing.T) {
		r := newRunner(t, "stubborn-parent")
		r.waitDelay = 100 * time.Millisecond
		require.ErrorIs(t, cancelRunning(t, r), context.Canceled, "must not wait for the child")
	})
	t.Run("deadline of the caller comes first", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
		defer cancel()
		_, err := newRunner(t, "hang").Run(ctx, "question")
		require.ErrorIs(t, err, context.DeadlineExceeded)
		require.NotErrorIs(t, err, ErrTimeout)
	})
	t.Run("canceled before it starts", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		r := newRunner(t, "hang")
		_, err := r.Run(ctx, "question")
		require.ErrorIs(t, err, context.Canceled)
		require.NoFileExists(t, filepath.Join(r.cfg.Dir, startedFile))
	})
}
