package clilang

import (
	"syscall"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/language"
)

func TestOSLanguages(t *testing.T) {
	langs := osLanguages()
	if len(langs) == 0 {
		t.Skip("AppleLanguages is not set in the macOS settings")
	}
	for _, l := range langs {
		_, err := language.Parse(l)
		assert.NoError(t, err, "every entry is a BCP 47 tag without quotes or commas: %q", l)
	}
}

func TestOSLanguagesCommandFails(t *testing.T) {
	// 把本进程能打开的文件数上限降到 0：启动 defaults 时打不开 /dev/null，命令执行失败。
	// 上限是整个进程的设置，用它的测试不能并行；执行完立刻恢复。
	var limit syscall.Rlimit
	require.NoError(t, syscall.Getrlimit(syscall.RLIMIT_NOFILE, &limit))
	langs := func() []string {
		require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &syscall.Rlimit{Cur: 0, Max: limit.Max}))
		defer func() { require.NoError(t, syscall.Setrlimit(syscall.RLIMIT_NOFILE, &limit)) }()
		return osLanguages()
	}()
	assert.Nil(t, langs, "no system languages when defaults cannot run")
}
