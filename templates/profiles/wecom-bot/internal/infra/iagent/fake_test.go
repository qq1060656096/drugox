package iagent

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// 测试不需要装任何 agent CLI：测试程序自己就是假的 CLI。环境变量 fakeEnv 有值时，它不执行测试，
// 而是照这个值扮演一种 CLI，见 fake。
const (
	// fakeEnv 是切换行为的环境变量。
	fakeEnv = "IAGENT_FAKE_CLI"
	// startedFile 是假 CLI 启动好以后在工作目录里写的文件，内容是进程 ID。
	startedFile = "started"
	// terminatedFile 是假 CLI 收到 SIGTERM 后在工作目录里写的文件。
	terminatedFile = "terminated"
	// hang 是假 CLI 一直不退出时睡多久：比测试等的时间都长，测试程序中途没了时也不会永远留着。
	hang = 10 * time.Minute
)

// TestMain 在 fakeEnv 有值时当假 CLI，不然执行测试。
func TestMain(m *testing.M) {
	if mode := os.Getenv(fakeEnv); mode != "" {
		os.Exit(fake(mode))
	}
	os.Exit(m.Run())
}

// fake 照 mode 扮演一种 CLI，返回退出码。
func fake(mode string) int {
	switch mode {
	case "echo": // 把收到的提示原样当成回答，前后加空白，过程打到标准错误
		fmt.Fprintln(os.Stderr, "thinking")
		fmt.Print("\n  ")
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			return fakeError(err)
		}
		fmt.Print("\n\n")
	case "args": // 打印收到的参数
		fmt.Printf("%q", os.Args[1:])
	case "ignore-prompt": // 不读标准输入就回答
		fmt.Print("answer")
	case "file": // 打印工作目录里 fact.md 的内容
		b, err := os.ReadFile("fact.md")
		if err != nil {
			return fakeError(err)
		}
		fmt.Printf("%s", b)
	case "env": // 打印几个环境变量，没有的打印 unset
		for _, name := range []string{"IAGENT_TEST_SECRET", "IAGENT_TEST_SECRET_HINT", "PWD"} {
			value, ok := os.LookupEnv(name)
			if !ok {
				value = "unset"
			}
			fmt.Printf("%s=%s\n", name, value)
		}
	case "fail": // 像 Claude Code 登录失败那样，错误打在标准输出
		fmt.Print("Not logged in")
		fmt.Fprintln(os.Stderr, "login required")
		return 1
	case "fail-noisy": // 标准错误很长
		fmt.Fprint(os.Stderr, strings.Repeat("错", 100_000), "last line\n")
		return 2
	case "blank": // 标准输出只有空白
		fmt.Print(" \n\t\n")
		fmt.Fprintln(os.Stderr, "nothing to say")
	case "huge": // 标准输出 3 MiB，远远超过管道能放下的
		fmt.Print(strings.Repeat("答", 1<<20))
	case "hang": // 一直不退出，收到 SIGTERM 时按系统的默认做法结束
		if err := writeStarted(); err != nil {
			return fakeError(err)
		}
		time.Sleep(hang)
	case "graceful": // 收到 SIGTERM 后打印没写完的回答，以 0 退出
		terminated := make(chan os.Signal, 1)
		signal.Notify(terminated, syscall.SIGTERM)
		if err := writeStarted(); err != nil {
			return fakeError(err)
		}
		select {
		case <-terminated:
		case <-time.After(hang):
			return 3
		}
		if err := os.WriteFile(terminatedFile, nil, 0o600); err != nil {
			return fakeError(err)
		}
		fmt.Print("partial answer")
	case "stubborn": // 不理 SIGTERM
		signal.Ignore(syscall.SIGTERM)
		if err := writeStarted(); err != nil {
			return fakeError(err)
		}
		time.Sleep(hang)
	case "orphan": // 回答完就退出，留下一个占着标准输出的子进程
		if err := startHoldStdout(); err != nil {
			return fakeError(err)
		}
		fmt.Print("answer")
	case "stubborn-parent": // 不理 SIGTERM，还有一个占着标准输出的子进程，像 sudo 和它用另一个账号执行的 CLI
		signal.Ignore(syscall.SIGTERM)
		if err := startHoldStdout(); err != nil {
			return fakeError(err)
		}
		if err := writeStarted(); err != nil {
			return fakeError(err)
		}
		time.Sleep(hang)
	case "hold-stdout": // 占着标准输出，不停地写空行，直到对方把管道关掉、写不进去
		for {
			if _, err := os.Stdout.WriteString("\n"); err != nil {
				return 0
			}
			time.Sleep(10 * time.Millisecond)
		}
	default:
		return fakeError(fmt.Errorf("unknown mode %q", mode))
	}
	return 0
}

// startHoldStdout 启动一个扮演 hold-stdout 的子进程，不等它结束。
func startHoldStdout() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(exe)
	child.Env = append(os.Environ(), fakeEnv+"=hold-stdout")
	child.Stdout = os.Stdout
	return child.Start()
}

// fakeError 把假 CLI 自己出的错打到标准错误，返回一个测试里不会用到的退出码。
func fakeError(err error) int {
	fmt.Fprintln(os.Stderr, "fake cli:", err)
	return 99
}

// writeStarted 写 startedFile。先写临时文件再改名，读的一方不会读到半截。
func writeStarted() error {
	tmp := startedFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, startedFile)
}

// newRunner 创建执行假 CLI 的 Runner，假 CLI 的行为是 mode，工作目录是新的临时目录。
func newRunner(t *testing.T, mode string, change ...func(*Config)) *Runner {
	t.Helper()
	t.Setenv(fakeEnv, mode)
	exe, err := os.Executable()
	require.NoError(t, err)
	cfg := Config{Command: []string{exe, "exec", "-"}, Dir: t.TempDir(), Timeout: time.Minute}
	for _, f := range change {
		f(&cfg)
	}
	r, err := New(cfg)
	require.NoError(t, err)
	return r
}

// startedPID 返回 r 执行的假 CLI 的进程 ID，它还没启动好时 ok 是 false。
func startedPID(r *Runner) (pid int, ok bool) {
	b, err := os.ReadFile(filepath.Join(r.cfg.Dir, startedFile))
	if err != nil {
		return 0, false
	}
	pid, err = strconv.Atoi(string(b))
	return pid, err == nil
}

// requireGone 检查进程 pid 已经结束。
func requireGone(t *testing.T, pid int) {
	t.Helper()
	p, err := os.FindProcess(pid)
	if err != nil {
		return // Windows 上进程不在时这里就出错
	}
	// 信号 0 不影响进程，只检查它在不在
	require.Error(t, p.Signal(syscall.Signal(0)), "process %d is still running", pid)
}
