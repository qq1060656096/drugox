package iagent

import (
	"context"
	"errors"
	"fmt"
	"time"
)

var (
	// ErrTimeout 表示 CLI 执行超过了 Config.Timeout。
	ErrTimeout = errors.New("iagent: timed out")
	// ErrEmpty 表示 CLI 正常退出，但是标准输出里没有内容。
	ErrEmpty = errors.New("iagent: no output")
)

// ExitError 表示 CLI 的退出码不是 0，这时它的标准输出不能当回答。
type ExitError struct {
	// Code 是退出码。
	Code int
	// Stderr 是标准错误的最后一段，给开发者查原因用，不要发给用户。
	Stderr string
}

// Error 返回退出码和标准错误的最后一段。
func (e *ExitError) Error() string {
	if e.Stderr == "" {
		return fmt.Sprintf("iagent: exit code %d", e.Code)
	}
	return fmt.Sprintf("iagent: exit code %d: %s", e.Code, e.Stderr)
}

// Config 说明怎么执行 CLI。
type Config struct {
	// Command 是命令和它的参数，如 ["codex", "exec", "-"]，直接执行，不经过 shell。
	Command []string
	// Dir 是 CLI 的工作目录。
	Dir string
	// Timeout 是执行一次最多用多久，超过就结束进程。
	Timeout time.Duration
	// DropEnv 是不传给 CLI 的环境变量名，如密钥；其他环境变量和当前进程的一样。
	DropEnv []string
}

// Runner 按 Config 执行 CLI，用 New 创建。
type Runner struct {
	cfg Config
}

// New 按 cfg 创建 Runner。
func New(cfg Config) (*Runner, error) {
	return &Runner{cfg: cfg}, nil
}

// Check 检查命令找不找得到，不执行它。
func (r *Runner) Check() error {
	return errors.New("iagent: check is not implemented")
}

// Run 执行一次 CLI：prompt 写进它的标准输入，返回它的标准输出。
func (r *Runner) Run(ctx context.Context, prompt string) (string, error) {
	return "", errors.New("iagent: run is not implemented")
}
