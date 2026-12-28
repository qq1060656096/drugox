package cli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
)

// TestNewAgentDocs 检查生成项目里给 agent 看的 docs/agent 说明没有过期：AGENTS.md 和说明之间的链接都指向存在的文件，
// 说明里用到的 module new 参数、drugox 命令和 make 目标都真实存在。项目不能加的功能（没有队列、发布的程序没挂
// serve、job、queue）不生成说明，AGENTS.md 里写明不能加。
func TestNewAgentDocs(t *testing.T) {
	docLink := regexp.MustCompile("`(docs/agent/[a-z-]+\\.md)`")
	mdLink := regexp.MustCompile(`\]\(([a-z-]+\.md)\)`)
	flag := regexp.MustCompile(`--(with-[a-z-]+|no-register)\b`)
	drugoxCmd := regexp.MustCompile(`go tool drugox ([a-z]+ [a-z]+)`)
	makeTarget := regexp.MustCompile("`make ([a-z-]+)")

	root := newRootCommand(t.Context(), "v0.1.0", clilang.Selection{Lang: clilang.SourceLanguage}, testLangEnv(t, nil), io.Discard, io.Discard)
	moduleNewCmd, _, err := root.Find([]string{"module", "new"})
	require.NoError(t, err)

	tests := []struct {
		name     string
		args     []string
		docs     []string // 按能力生成的说明；module-reference.md、module-cmd.md、module-resource.md 总是有
		cannot   []string // AGENTS.md 里写明不能加的原因
		hasQueue bool
	}{
		{name: "queue none", args: []string{"--queue", "none"}, docs: []string{"module-http.md", "module-job.md"}, cannot: []string{"项目没有队列"}},
		{name: "queue database", args: []string{"--queue", "database"}, docs: []string{"module-http.md", "module-job.md", "module-queue.md"}, hasQueue: true},
		{
			name: "jobs only", args: []string{"--queue", "database", "--commands", "job,version"},
			docs: []string{"module-job.md"}, cannot: []string{"发布的程序没有 `serve`", "发布的程序没有 `queue` 命令"}, hasQueue: true,
		},
		{
			name: "migrations only", args: []string{"--commands", "migrate,version"},
			cannot: []string{"发布的程序没有 `serve`", "发布的程序没有 `job` 命令", "项目没有队列"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			queue := map[bool]string{false: "none", true: "database"}[tt.hasQueue]
			dir := newProject(t, tt.args...)
			agents := readText(t, dir, "AGENTS.md")
			canConsume := slices.Contains(tt.docs, "module-queue.md")
			for _, option := range []string{"--with-queue", "--consume"} {
				assert.Equal(t, canConsume, strings.Contains(agents, option), "guidance for %s", option)
			}
			indexed := docLink.FindAllStringSubmatch(agents, -1)
			var listed []string
			for _, m := range indexed {
				assert.FileExists(t, filepath.Join(dir, m[1]))
				listed = append(listed, filepath.Base(m[1]))
			}
			want := append([]string{"module-reference.md", "module-cmd.md", "module-resource.md"}, tt.docs...)
			assert.ElementsMatch(t, want, listed, "AGENTS.md lists the common steps and the features the project can add")
			for _, reason := range tt.cannot {
				assert.Contains(t, agents, "不能加："+reason)
			}

			docs, err := filepath.Glob(filepath.Join(dir, "docs", "agent", "*.md"))
			require.NoError(t, err)
			require.Len(t, docs, len(indexed), "every doc is listed in AGENTS.md")
			makefile := readText(t, dir, "Makefile")
			for _, path := range docs {
				b, err := os.ReadFile(path)
				require.NoError(t, err)
				text, name := string(b), filepath.Base(path)
				assert.Contains(t, agents, "docs/agent/"+name, "%s is listed in AGENTS.md", name)
				for _, m := range mdLink.FindAllStringSubmatch(text, -1) {
					assert.FileExists(t, filepath.Join(dir, "docs", "agent", m[1]), "link in %s", name)
				}
				for _, m := range flag.FindAllStringSubmatch(text, -1) {
					assert.NotNil(t, moduleNewCmd.Flags().Lookup(m[1]), "module new flag --%s in %s", m[1], name)
				}
				for _, m := range drugoxCmd.FindAllStringSubmatch(text, -1) {
					c, _, err := root.Find(strings.Fields(m[1]))
					if assert.NoError(t, err, "command %q in %s", m[1], name) {
						assert.Equal(t, m[1], strings.TrimPrefix(c.CommandPath(), "drugox "), "command %q in %s", m[1], name)
					}
				}
				for _, m := range makeTarget.FindAllStringSubmatch(text, -1) {
					if m[1] == "consumer" && queue == "none" {
						continue // 只有有队列的项目才有，说明里写了没有队列时不能加
					}
					assert.True(t, strings.Contains(makefile, "\n"+m[1]+":"), "make target %q in %s", m[1], name)
				}
			}
		})
	}
}

// TestProfileAgentDocs 检查项目实际生成的说明，避免把通用启动方式套在特殊项目上。
func TestProfileAgentDocs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		queue bool
		want  []string
	}{
		{"empty", false, []string{"当前没有示例模块"}},
		{"lite", false, []string{"单模块"}},
		{"queue", true, []string{"bookimport", "make consumer"}},
		{"standard", false, []string{"book/stock"}},
		{"standard-queue", true, []string{"lending.ReaderExists", "make consumer"}},
		{"tenant-db", true, []string{"s.tenancy.Transaction", "Tenancy.DB(ctx)", "未实现用户鉴权"}},
		{"saas", false, []string{"idb.Public.Transaction", "idb.Business.DB(ctx)", "apps grant", "TenantShards"}},
		{"wecom-bot", true, []string{"cp .env.example .env", "bot ask", "bot run", "make consumer"}},
		{"hello", false, []string{"扁平", "handler.go"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := newProject(t, "--profile", tc.name)
			agents := readText(t, dir, "AGENTS.md")
			for _, part := range tc.want {
				assert.Contains(t, agents, part)
			}
			assert.Equal(t, tc.queue, strings.Contains(agents, "--with-queue"))
			assert.Equal(t, tc.queue, strings.Contains(agents, "--consume"))
			if tc.name == "hello" {
				assert.NotContains(t, agents, "mdb.Default")
				return
			}
			assert.Contains(t, agents, "事务只由 `service` 开启")
			assert.Contains(t, agents, "只有 `data` 取 DB")
			if !tc.queue {
				assert.Contains(t, agents, "go tool drugox queue add database")
			}
			if tc.name == "wecom-bot" {
				_, start, ok := strings.Cut(agents, "## 开发与验证")
				require.True(t, ok)
				assert.NotContains(t, start, "make run")
			}
		})
	}
}
