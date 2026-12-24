package iagent

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// run 用 sh 执行 script，当作 agent CLI；工作目录里有一个文件 fact.md。
func run(t *testing.T, script string, timeout time.Duration) (answer, stderr string, err error) {
	t.Helper()
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "fact.md"), []byte("5 books"), 0o600))
	r, err := New(Config{Command: []string{"sh", "-c", script}, Dir: dir, Timeout: timeout, DropEnv: []string{"BOT_SECRET"}})
	require.NoError(t, err)
	var buf bytes.Buffer
	answer, err = r.Run(t.Context(), "How many?", &buf)
	return answer, buf.String(), err
}

// TestRun 检查提示从标准输入传进去、在工作目录里执行、标准输出是回答、密钥不传给 CLI。
func TestRun(t *testing.T) {
	t.Setenv("BOT_SECRET", "s3cret")
	t.Setenv("OTHER", "kept")
	answer, stderr, err := run(t, `echo thinking >&2; echo; cat; echo " $(cat fact.md) [$BOT_SECRET] [$OTHER]"; echo`, time.Minute)
	require.NoError(t, err)
	assert.Equal(t, "How many? 5 books [] [kept]", answer)
	assert.Equal(t, "thinking\n", stderr)
}

// TestRunFailures 检查出错时没有回答，错误里也不带 CLI 的输出。
func TestRunFailures(t *testing.T) {
	tests := []struct {
		name, script string
		timeout      time.Duration
		wantErr      string
	}{
		{name: "exit code", script: "echo not logged in; exit 1", timeout: time.Minute, wantErr: "iagent: run sh: exit status 1"},
		{name: "no output", script: "echo ' '", timeout: time.Minute, wantErr: "iagent: sh printed no answer"},
		{name: "timeout", script: "trap 'echo partial; exit 0' TERM; sleep 60 & wait", timeout: 200 * time.Millisecond, wantErr: "iagent: sh stopped before it answered"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			answer, _, err := run(t, tt.script, tt.timeout)
			require.ErrorContains(t, err, tt.wantErr)
			assert.Empty(t, answer)
			assert.NotContains(t, err.Error(), "logged in")
		})
	}
}

// TestRunProcessGroup 检查 CLI 在自己的进程组里：在终端里按 Ctrl+C 时信号发给整个前台进程组，不能打断它。
func TestRunProcessGroup(t *testing.T) {
	answer, _, err := run(t, `echo $$; ps -o pgid= -p $$`, time.Minute)
	require.NoError(t, err)
	ids := strings.Fields(answer)
	require.Len(t, ids, 2)
	assert.Equal(t, ids[0], ids[1], "the CLI leads its own process group")
}

// TestNew 检查配置不完整时返回错误，CLI 没装时执行才报错。
func TestNew(t *testing.T) {
	_, err := New(Config{Timeout: time.Second})
	require.Error(t, err)
	_, err = New(Config{Command: []string{"sh"}})
	require.Error(t, err)

	r, err := New(Config{Command: []string{"no-such-cli"}, Timeout: time.Second})
	require.NoError(t, err)
	_, err = r.Run(context.Background(), "", nil)
	require.ErrorContains(t, err, "no-such-cli")
}
