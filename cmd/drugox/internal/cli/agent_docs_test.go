package cli

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/internal/clilang"
)

// TestNewAgentDocs 检查生成项目里给 agent 看的 docs/agent 说明没有过期：AGENTS.md 和说明之间的链接都指向存在的文件，
// 说明里用到的 module new 参数、drugox 命令和 make 目标都真实存在。
func TestNewAgentDocs(t *testing.T) {
	docLink := regexp.MustCompile("`(docs/agent/[a-z-]+\\.md)`")
	mdLink := regexp.MustCompile(`\]\(([a-z-]+\.md)\)`)
	flag := regexp.MustCompile(`--(with-[a-z-]+|no-register)\b`)
	drugoxCmd := regexp.MustCompile(`go tool drugox ([a-z]+ [a-z]+)`)
	makeTarget := regexp.MustCompile("`make ([a-z-]+)")

	root := newRootCommand(t.Context(), "v0.1.0", clilang.Selection{Lang: clilang.SourceLanguage}, testLangEnv(t, nil), io.Discard, io.Discard)
	moduleNewCmd, _, err := root.Find([]string{"module", "new"})
	require.NoError(t, err)

	for _, queue := range []string{"none", "database"} {
		t.Run("queue "+queue, func(t *testing.T) {
			dir := newProject(t, "--queue", queue)
			agents := readText(t, dir, "AGENTS.md")
			indexed := docLink.FindAllStringSubmatch(agents, -1)
			require.Len(t, indexed, 6, "AGENTS.md lists the common steps and the five features")
			for _, m := range indexed {
				assert.FileExists(t, filepath.Join(dir, m[1]))
			}
			assert.Equal(t, queue == "none", strings.Contains(agents, "项目没有队列"), "the queue row says whether the project has a queue")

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
