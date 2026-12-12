package data

import (
	"io/fs"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mmigrate"

	"github.com/qq1060656096/drugox/profiles/saas/migrations"
)

// TestTableName 检查 record 的表名就是本模块的迁移建的表：改了其中一个，另一个也要跟着改。
// 本模块的迁移是项目 migrations/business/（租户库）下文件名里的模块是 article 的文件。
func TestTableName(t *testing.T) {
	entries, err := fs.ReadDir(migrations.FS, "business")
	require.NoError(t, err)
	var all strings.Builder
	for _, e := range entries {
		if f, ok := mmigrate.ParseFile(e.Name()); ok && f.Module == "article" {
			data, err := fs.ReadFile(migrations.FS, "business/"+e.Name())
			require.NoError(t, err)
			all.Write(data)
		}
	}
	create := regexp.MustCompile("(?i)CREATE TABLE (IF NOT EXISTS )?`?" + regexp.QuoteMeta(record{}.TableName()) + "`?\\s*\\(")
	assert.Regexp(t, create, all.String())
}
