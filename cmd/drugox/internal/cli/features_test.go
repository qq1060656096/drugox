package cli

import (
	"io/fs"
	"path"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/templates"
)

// TestApplyFeatures 检查功能标记按打开的功能留下一段，源码里注释掉的段去掉注释符号。
func TestApplyFeatures(t *testing.T) {
	src := strings.Join([]string{
		"package x",
		"",
		"//drugox:if job",
		"const job = 1",
		"//drugox:end",
		"",
		"//drugox:if tenant_dbs",
		"// const db = \"dbs\"",
		"//",
		"//\t// note",
		"//drugox:elif tenant_rows",
		"const db = \"rows\"",
		"//drugox:else",
		"// const db = \"shared\"",
		"//drugox:end",
		"",
		"func f() {",
		"\t//drugox:if !queue",
		"\t// g()",
		"\t//drugox:end",
		"}",
		"",
	}, "\n")
	for _, tc := range []struct {
		name string
		on   featureSet
		want string
	}{
		{"source", sourceFeatures, "package x\n\nconst job = 1\n\nconst db = \"rows\"\n\nfunc f() {\n}\n"},
		{"none", newFeatureSet(), "package x\n\nconst db = \"shared\"\n\nfunc f() {\n\tg()\n}\n"},
		{"tenant dbs", newFeatureSet("tenant_dbs", "queue"), "package x\n\nconst db = \"dbs\"\n\n\t// note\n\nfunc f() {\n}\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, keep, err := applyFeatures("x.go", []byte(src), tc.on)
			require.NoError(t, err)
			assert.True(t, keep)
			assert.Equal(t, tc.want, string(out))
		})
	}
}

// TestApplyFeaturesNested 检查嵌套的块：外层的段没选中时里面的都去掉，外层注释掉时里面只去掉一层注释符号。
func TestApplyFeaturesNested(t *testing.T) {
	src := strings.Join([]string{
		"//drugox:if job",
		"a()",
		"//drugox:if tenant_rows",
		"b()",
		"//drugox:else",
		"// c()",
		"//drugox:end",
		"//drugox:end",
		"//drugox:if tenant_dbs",
		"// d()",
		"//drugox:if job",
		"// e()",
		"//drugox:end",
		"//drugox:end",
		"",
	}, "\n")
	for _, tc := range []struct {
		on   featureSet
		want string
	}{
		{sourceFeatures, "a()\nb()\n"},
		{newFeatureSet("job"), "a()\nc()\n"},
		{newFeatureSet("tenant_rows"), ""},
		{newFeatureSet("tenant_dbs", "job"), "a()\nc()\nd()\ne()\n"},
		{newFeatureSet("tenant_dbs"), "d()\n"},
	} {
		out, _, err := applyFeatures("x.go", []byte(src), tc.on)
		require.NoError(t, err)
		assert.Equal(t, tc.want, string(out), tc.on)
	}
}

// TestApplyFeaturesFile 检查 drugox:file 决定文件要不要，以及其他注释符号。
func TestApplyFeaturesFile(t *testing.T) {
	_, keep, err := applyFeatures("x.go", []byte("//drugox:file queue\n\npackage x\n"), newFeatureSet())
	require.NoError(t, err)
	assert.False(t, keep)
	out, keep, err := applyFeatures("x.go", []byte("//drugox:file queue\n\npackage x\n"), newFeatureSet("queue"))
	require.NoError(t, err)
	assert.True(t, keep)
	assert.Equal(t, "package x\n", string(out))

	sql := "CREATE TABLE t (\n    id INT,\n    -- drugox:if tenant_rows\n    tenant_id TEXT,\n    -- drugox:end\n    name TEXT\n);\n"
	out, _, err = applyFeatures("x.sql", []byte(sql), newFeatureSet())
	require.NoError(t, err)
	assert.Equal(t, "CREATE TABLE t (\n    id INT,\n    name TEXT\n);\n", string(out))

	toml := "# drugox:if tenant_dbs\n# [a]\n# other = \"b\"\n# drugox:end\n"
	out, _, err = applyFeatures("x.toml", []byte(toml), newFeatureSet("tenant_dbs"))
	require.NoError(t, err)
	assert.Equal(t, "[a]\nother = \"b\"\n", string(out))

	plain := []byte("no markers // drugox:if x\n")
	out, keep, err = applyFeatures("x.txt", plain, newFeatureSet())
	require.NoError(t, err)
	assert.True(t, keep)
	assert.Equal(t, plain, out, "files that cannot hold markers are not changed")
}

// TestApplyFeaturesErrors 检查写错的标记报错，错误里有文件名和行号。
func TestApplyFeaturesErrors(t *testing.T) {
	for name, src := range map[string]string{
		"unknown feature":   "//drugox:if cache\n//drugox:end\n",
		"bad condition":     "//drugox:if queue ||\n//drugox:end\n",
		"unknown directive": "//drugox:unless queue\n",
		"unclosed":          "//drugox:if queue\nx\n",
		"stray end":         "//drugox:end\n",
		"stray else":        "//drugox:else\n",
		"stray elif":        "//drugox:elif job\n",
		"else with cond":    "//drugox:if queue\n//drugox:else job\n//drugox:end\n",
		"late file":         "package x\n//drugox:file queue\n",
		"not commented":     "//drugox:if tenant_dbs\nconst x = 1\n//drugox:end\n",
	} {
		_, _, err := applyFeatures("x.go", []byte(src), newFeatureSet())
		require.Error(t, err, name)
		assert.Contains(t, err.Error(), "x.go:", name)
	}
}

// TestSourceMarkers 检查骨架里所有模块和迁移的功能标记都能处理：打开任意功能组合都不报错，
// 打开 SourceFeatures 时除了去掉标记和注释掉的段，源码原样留下。
func TestSourceMarkers(t *testing.T) {
	src := templates.Project()
	combos := []featureSet{
		sourceFeatures, newFeatureSet("crud"), newFeatureSet("crud", "queue"), newFeatureSet("crud", "job"), newFeatureSet("crud", "http"),
		newFeatureSet("crud", "tenant_dbs"), newFeatureSet("crud", "http", "tenant_dbs", "queue", "job"), newFeatureSet("crud", "tenant_rows", "job"),
		newFeatureSet("consume"),
	}
	checked := 0
	err := fs.WalkDir(src, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		if !strings.HasPrefix(name, templates.ModuleRoot+"/") && !strings.HasPrefix(name, templates.MigrationsDir+"/") {
			return nil
		}
		data, err := fs.ReadFile(src, name)
		if err != nil {
			return err
		}
		if !strings.Contains(string(data), "drugox:") {
			return nil
		}
		checked++
		for _, on := range combos {
			if _, _, err := applyFeatures(name, data, on); err != nil {
				return err
			}
		}
		out, keep, _ := applyFeatures(name, data, sourceFeatures)
		require.True(t, keep, name)
		prefix := commentPrefixes[path.Ext(name)]
		var lines []string
		for line := range strings.Lines(string(data)) {
			if _, ok, _ := parseDirective(line, prefix); !ok {
				lines = append(lines, line)
			}
		}
		// 源码去掉标记后的每一行都按顺序出现在结果里，结果没有多出来的行
		rest := lines
		for line := range strings.Lines(string(out)) {
			for len(rest) > 0 && rest[0] != line {
				rest = rest[1:]
			}
			require.NotEmpty(t, rest, "%s: line %q is not in the source", name, line)
			rest = rest[1:]
		}
		return nil
	})
	require.NoError(t, err)
	assert.NotZero(t, checked)
}
