package iagent

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"
)

// waitDelay 是发出 SIGTERM 后等进程退出的时间，过了就强制结束；
// 进程退出后，它的子进程还占着管道时，也最多等这么久。
const waitDelay = 5 * time.Second

var (
	// ErrTimeout 表示 CLI 执行超过了 Config.Timeout。
	ErrTimeout = errors.New("iagent: timed out")
	// ErrEmpty 表示 CLI 正常退出，但是标准输出里没有内容。
	ErrEmpty = errors.New("iagent: no output")
)

// ExitError 表示 CLI 的退出码不是 0，这时它的标准输出不能当回答。
type ExitError struct {
	// Code 是退出码，进程被信号结束时是 -1。
	Code int
	// Stderr 是标准错误的最后一段，给开发者查原因用，不要发给用户。
	// 有的 CLI（如 Codex）会在标准错误里重复问题和回答，写日志时也要当心。
	Stderr string
	// StdoutBytes 是标准输出有多少字节。有的 CLI（如 Claude Code）把错误打在标准输出，
	// 这里不带内容，免得被当成回答；不是 0 时，在终端里执行一次同样的命令就能看到。
	StdoutBytes int
}

// Error 返回退出码、标准输出的字节数和标准错误的最后一段。
func (e *ExitError) Error() string {
	msg := fmt.Sprintf("iagent: exit code %d, %d bytes on stdout", e.Code, e.StdoutBytes)
	if e.Stderr == "" {
		return msg
	}
	return msg + ": " + e.Stderr
}

// Config 说明怎么执行 CLI。
type Config struct {
	// Command 是命令和它的参数，如 ["codex", "exec", "-"]，直接执行，不经过 shell。
	// 命令只写名字时在 PATH 里找，写成相对路径（如 ./agent.sh）时以调用 New 时的当前目录为准，不是 Dir。
	Command []string
	// Dir 是 CLI 的工作目录，必须存在；相对路径以调用 New 时的当前目录为准。
	Dir string
	// Timeout 是执行一次最多用多久，超过就结束进程。
	Timeout time.Duration
	// DropEnv 是不传给 CLI 的环境变量名，如密钥；其他环境变量和当前进程的一样。
	DropEnv []string
}

// Runner 按 Config 执行 CLI，用 New 创建，可以同时在多个 goroutine 里用。
type Runner struct {
	cfg       Config        // Dir 和带路径的 Command[0] 都已经换成绝对路径
	waitDelay time.Duration // 就是常量 waitDelay，测试里改短
}

// New 按 cfg 创建 Runner。命令为空、Timeout 不大于 0、Dir 不是存在的目录时返回错误；
// 命令找不找得到由 Check 检查。
func New(cfg Config) (*Runner, error) {
	if len(cfg.Command) == 0 || cfg.Command[0] == "" {
		return nil, errors.New("iagent: command is empty")
	}
	if cfg.Timeout <= 0 {
		return nil, fmt.Errorf("iagent: timeout must be greater than 0, got %s", cfg.Timeout)
	}
	if cfg.Dir == "" {
		return nil, errors.New("iagent: dir is empty")
	}
	info, err := os.Stat(cfg.Dir)
	if err != nil {
		return nil, fmt.Errorf("iagent: dir: %w", err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("iagent: dir %q is not a directory", cfg.Dir)
	}
	if cfg.Dir, err = filepath.Abs(cfg.Dir); err != nil {
		return nil, fmt.Errorf("iagent: dir: %w", err)
	}

	// 复制一份：下面要改 Command，也免得调用方以后改动影响这里
	cfg.Command, cfg.DropEnv = slices.Clone(cfg.Command), slices.Clone(cfg.DropEnv)
	// 只有名字的命令在 PATH 里找，不用换；带路径的不换的话，os/exec 会按 Dir 去找
	if name := cfg.Command[0]; filepath.Base(name) != name {
		if cfg.Command[0], err = filepath.Abs(name); err != nil {
			return nil, fmt.Errorf("iagent: command: %w", err)
		}
	}
	return &Runner{cfg: cfg, waitDelay: waitDelay}, nil
}

// Check 检查命令找不找得到，不执行它。
// 命令是 sudo、timeout 这类时只检查它自己，查不出后面真正的 CLI 装没装。
func (r *Runner) Check() error {
	if _, err := exec.LookPath(r.cfg.Command[0]); err != nil {
		return fmt.Errorf("iagent: cannot find command %q, check bot.agent.command in config/config.yaml: %w", r.cfg.Command[0], err)
	}
	return nil
}

// Run 执行一次 CLI：prompt 写进它的标准输入，返回它的标准输出，去掉首尾的空白。
// 标准输出最多收 1 MiB，多出来的丢掉。
//
// 超过 Config.Timeout 返回 ErrTimeout；ctx 取消或到期时返回的错误包着 ctx.Err()，用 errors.Is 判断。
// 这两种情况都先发 SIGTERM，5 秒后还没退出就强制结束，进程退出后才返回。
// 结束的只是 Command 这一个进程，它启动的子进程不一定跟着结束，如用 sudo 换了账号执行的 CLI：有的版本的 sudo
// 不转 SIGTERM，强制结束 sudo 时更没有机会转，CLI 就留在后台。所以这样的命令要自己带上 timeout -k，
// 时间设得比 Config.Timeout 短；被它结束时返回的是 *ExitError，不是 ErrTimeout。
func (r *Runner) Run(ctx context.Context, prompt string) (string, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, r.cfg.Timeout, ErrTimeout)
	defer cancel()

	name := r.cfg.Command[0]
	cmd := exec.CommandContext(ctx, name, r.cfg.Command[1:]...)
	cmd.Dir = r.cfg.Dir
	// 设好 Dir 以后再取：Environ 里的 PWD 已经换成 Dir，用 os.Environ 的话，CLI 看到的还是应用的当前目录
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		return slices.Contains(r.cfg.DropEnv, key)
	})
	cmd.Stdin = strings.NewReader(prompt)
	var stdout head
	var stderr tail
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	// stopped 表示 ctx 结束时进程还在运行。Cancel 在另一个 goroutine 里执行，但是一定在 Wait 返回之前，
	// Wait 之后再读 stopped 没有竞争
	stopped := false
	cmd.Cancel = func() error {
		err := terminate(cmd.Process)
		stopped = !errors.Is(err, os.ErrProcessDone)
		return err
	}
	cmd.WaitDelay = r.waitDelay

	if err := cmd.Start(); err != nil {
		if ctx.Err() != nil {
			return "", stopError(ctx)
		}
		return "", fmt.Errorf("iagent: start %q: %w", name, err)
	}
	err := cmd.Wait()
	// 先看是不是被提前结束的：收到 SIGTERM 后有的 CLI 会以 0 退出，这时的输出不完整，不能当回答
	if stopped {
		return "", stopError(ctx)
	}
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		return "", &ExitError{Code: exit.ExitCode(), Stderr: stderr.String(), StdoutBytes: stdout.total}
	}
	// ErrWaitDelay 表示进程已经以 0 退出，只是它留下的子进程还占着管道，这时回答是完整的
	if err != nil && !errors.Is(err, exec.ErrWaitDelay) {
		return "", fmt.Errorf("iagent: run %q: %w", name, err)
	}
	answer := strings.TrimSpace(stdout.String())
	if answer == "" {
		return "", ErrEmpty
	}
	return answer, nil
}

// terminate 让进程结束。先发 SIGTERM：有的 CLI 只是个启动脚本，收到后会转给真正的程序，直接 Kill 会留下那个程序。
// 发不出去时（如 Windows 没有这个信号）才 Kill。
func terminate(p *os.Process) error {
	err := p.Signal(syscall.SIGTERM)
	if err == nil || errors.Is(err, os.ErrProcessDone) {
		return err
	}
	return p.Kill()
}

// stopError 返回 ctx 结束的原因：是 Run 自己的超时就返回 ErrTimeout，不然是调用方的 ctx 取消或到期。
func stopError(ctx context.Context) error {
	if errors.Is(context.Cause(ctx), ErrTimeout) {
		return ErrTimeout
	}
	return fmt.Errorf("iagent: %w", ctx.Err())
}
