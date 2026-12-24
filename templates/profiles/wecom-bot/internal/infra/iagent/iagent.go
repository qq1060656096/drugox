package iagent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"time"
)

// Config 说明怎么执行 CLI。
type Config struct {
	// Command 是命令和它的参数，如 ["codex", "exec", "-"]，直接执行，不经过 shell。
	Command []string `mapstructure:"command"`
	// Dir 是 CLI 的工作目录，它根据这个目录里的文件回答。
	Dir string `mapstructure:"dir"`
	// Timeout 是执行一次最多用多久，超过就结束进程。
	Timeout time.Duration `mapstructure:"timeout"`
	// DropEnv 是不传给 CLI 的环境变量名，如密钥；其他环境变量和当前进程的一样。
	DropEnv []string `mapstructure:"-"`
}

// Runner 按 Config 执行 CLI，用 New 创建，可以同时在多个 goroutine 里用。
type Runner struct {
	cfg Config
}

// New 按 cfg 创建 Runner。命令为空、Timeout 不大于 0 时返回错误；CLI 装没装要到 Run 才知道。
func New(cfg Config) (*Runner, error) {
	if len(cfg.Command) == 0 || cfg.Timeout <= 0 {
		return nil, errors.New("iagent: command must not be empty and timeout must be greater than 0")
	}
	return &Runner{cfg: cfg}, nil
}

// Run 执行一次 CLI：prompt 写进它的标准输入，返回它的标准输出，去掉首尾的空白。
//
// CLI 的标准错误（执行的过程）写到 stderr，为 nil 时丢掉。有的 CLI 会在那里重复问题和回答，不要写进日志。
// 超过时间、退出码不是 0、没有输出时返回错误，这时的输出不能当回答，错误里也不带它。
func (r *Runner) Run(ctx context.Context, prompt string, stderr io.Writer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, r.cfg.Timeout)
	defer cancel()

	name := r.cfg.Command[0]
	var stdout bytes.Buffer
	cmd := exec.CommandContext(ctx, name, r.cfg.Command[1:]...)
	cmd.Dir = r.cfg.Dir
	cmd.Env = slices.DeleteFunc(cmd.Environ(), func(kv string) bool {
		key, _, _ := strings.Cut(kv, "=")
		return slices.Contains(r.cfg.DropEnv, key)
	})
	cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader(prompt), &stdout, stderr
	// 放进单独的进程组：在终端里按 Ctrl+C 停止消费者时，CLI 不会跟着收到信号，能把手上的问题答完。
	// 要结束时给整个组发 SIGTERM，CLI 启动的子进程也收得到；5 秒后 CLI 还没退出再强制结束它
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGTERM) }
	cmd.WaitDelay = 5 * time.Second

	err := cmd.Run()
	switch {
	case ctx.Err() != nil: // 收到 SIGTERM 后有的 CLI 以 0 退出，所以先看是不是被提前结束的
		return "", fmt.Errorf("iagent: %s stopped before it answered: %w", name, ctx.Err())
	case err != nil && !errors.Is(err, exec.ErrWaitDelay): // ErrWaitDelay：正常退出了，只是留下的子进程还占着管道
		return "", fmt.Errorf("iagent: run %s: %w", name, err)
	}
	answer := strings.TrimSpace(stdout.String())
	if answer == "" {
		return "", fmt.Errorf("iagent: %s printed no answer", name)
	}
	return answer, nil
}
