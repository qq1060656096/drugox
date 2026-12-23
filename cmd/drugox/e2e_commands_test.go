//go:build e2e

package main

import (
	"path/filepath"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestE2EBuiltinCommands 检查 drugox new --commands、--no-commands 生成的项目（空项目 empty，只有它能配这两个参数）：
// 发布的程序只有列出的自带命令和模块的命令，make init 带构建标签照常执行迁移，make build-ops 编译出带全部自带命令的程序，
// module new 不生成 HTTP 接口。
// 应用按配置的默认语言（zh-CN）报错，未知命令的断言两种语言都认。
func TestE2EBuiltinCommands(t *testing.T) {
	t.Run("job and version", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--commands", "job,version")
		assert.Contains(t, p.read(".drugox.yaml"), "profile: empty")
		out := p.moduleNew("order", "--with-job")
		assert.NotContains(t, out, "curl")
		assert.NoFileExists(t, filepath.Join(p.dir, "internal/module/order/entry/http.go"))
		p.check()
		p.init()
		p.build()

		help := p.app("--help")
		for _, name := range []string{"help", "job", "version", "order"} {
			assert.Regexp(t, `(?m)^  `+name+`\s`, help)
		}
		for _, name := range []string{"serve", "migrate", "queue", "config", "lang", "module", "route", "completion"} {
			assert.NotRegexp(t, `(?m)^  `+regexp.QuoteMeta(name)+`\s`, help)
		}
		assert.Regexp(t, `(unknown command|未知命令) "migrate"`, p.appFails("migrate", "up"))

		decode[product](t, p.app("order", "create", "--name", "Desk"))
		assert.Contains(t, p.app("job", "run", "order:purge_inactive"), "count=0")

		run(t, p.dir, "make", "build-ops")
		ops := filepath.Join(p.dir, "bin", "demo-ops")
		assert.Contains(t, run(t, p.dir, ops, "--help"), "migrate")
		// 模块的迁移在 default 分组，已经执行：目标库、驱动、执行到的序号、最大序号、待执行的序号
		assert.Regexp(t, `(?m)^default\.default\s+sqlite\s+000001\s+000001\s+-\s*$`, run(t, p.dir, ops, "migrate", "status"))
	})

	t.Run("no commands", func(t *testing.T) {
		t.Parallel()
		p := newProject(t, "--no-commands")
		p.moduleNew("item")
		p.check()
		p.init()
		p.build()

		help := p.app("--help")
		assert.Regexp(t, `(?m)^  item\s`, help)
		assert.NotRegexp(t, `(?m)^  (serve|version|job|migrate)\s`, help)
		decode[product](t, p.app("item", "create", "--name", "Desk"))
		assert.Regexp(t, `(unknown command|未知命令) "version"`, p.appFails("version"))
	})
}
