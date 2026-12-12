package extract

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mlang"
)

// text 返回 T 提取出的消息。
func text(s string) Message {
	return Message{ID: s, Other: s}
}

// contextual 返回 TC 提取出的消息。
func contextual(msgctx, s string) Message {
	return Message{ID: msgctx + mlang.ContextSeparator + s, Context: msgctx, Other: s}
}

// plural 返回 FormatPlural 提取出的消息。
func plural(one, other string) Message {
	return Message{ID: other, One: one, Other: other}
}

// readFile 返回 path 的内容。
func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	return string(data)
}

// fileNames 返回目录 dir 里的文件名。
func fileNames(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func TestWriteFile(t *testing.T) {
	tests := []struct {
		name    string
		old     string // 已有文件的内容，为空表示文件不存在
		msgs    []Message
		opts    WriteOptions
		want    string
		wantRes WriteResult
	}{
		{
			name: "new file",
			msgs: []Message{
				text("Article not found"),
				contextual("verb", "Open"),
				plural("{{.Count}} item", "{{.Count}} items"),
				text("Version 2.0 is out. Update now."),
			},
			want: `["Article not found"]
other = ""

["Version 2.0 is out. Update now."]
other = ""

["verb\u0004Open"]
other = ""

["{{.Count}} items"]
one = ""
other = ""
`,
			wantRes: WriteResult{Added: 4},
		},
		{
			name: "keep translations and other fields",
			old: `# comments are not kept
["Save"]
description = "button label"
other = "保存"

["{{.Count}} items"]
other = "{{.Count}} 件商品"
few = "{{.Count}} few"
`,
			msgs: []Message{text("Save"), plural("{{.Count}} item", "{{.Count}} items"), text("Cancel")},
			want: `["Cancel"]
other = ""

["Save"]
description = "button label"
other = "保存"

["{{.Count}} items"]
one = ""
few = "{{.Count}} few"
other = "{{.Count}} 件商品"
`,
			wantRes: WriteResult{Added: 1, Kept: 2},
		},
		{
			name: "obsolete kept",
			old:  "[\"Old\"]\nother = \"旧的\"\n",
			msgs: []Message{text("Save")},
			want: `["Old"]
other = "旧的"

["Save"]
other = ""
`,
			wantRes: WriteResult{Added: 1, Obsolete: 1},
		},
		{
			name: "prune",
			old:  "[\"Old\"]\nother = \"旧的\"\n",
			msgs: []Message{text("Save")},
			opts: WriteOptions{Prune: true},
			want: `["Save"]
other = ""
`,
			wantRes: WriteResult{Added: 1, Obsolete: 1, Pruned: 1},
		},
		{
			name:    "shorthand value",
			old:     "\"Save\" = \"保存\"\n",
			msgs:    []Message{text("Save")},
			want:    "[\"Save\"]\nother = \"保存\"\n",
			wantRes: WriteResult{Kept: 1},
		},
		{
			name: "normalized quoting",
			old: `['Multi']
'note 1' = 'literal \n'
other = """
line1
line2"""
`,
			msgs: []Message{text("Multi")},
			want: `["Multi"]
"note 1" = "literal \\n"
other = "line1\nline2"
`,
			wantRes: WriteResult{Kept: 1},
		},
		{
			name: "escaped key",
			msgs: []Message{text("Say \"hi\" \\ tab\tnewline\n")},
			want: `["Say \"hi\" \\ tab\tnewline\n"]
other = ""
`,
			wantRes: WriteResult{Added: 1},
		},
		{
			name:    "duplicate messages counted once",
			msgs:    []Message{text("Save"), text("Save"), plural("One save", "Save")},
			want:    "[\"Save\"]\none = \"\"\nother = \"\"\n",
			wantRes: WriteResult{Added: 1},
		},
		{
			name: "no messages",
			want: "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "translations")
			path := filepath.Join(dir, "zh-CN.toml")
			if tt.old != "" {
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(path, []byte(tt.old), 0o644))
			}

			res, err := WriteFile(path, tt.msgs, tt.opts)
			require.NoError(t, err)
			assert.Equal(t, tt.wantRes, res)
			assert.Equal(t, tt.want, readFile(t, path))
			assert.Equal(t, []string{"zh-CN.toml"}, fileNames(t, dir), "temporary file must be removed")
		})
	}
}

func TestWriteFileStable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zh-CN.toml")
	msgs := []Message{
		text("Save"),
		text("Article not found"),
		contextual("verb", "Open"),
		contextual("adjective", "Open"),
		plural("{{.Count}} item", "{{.Count}} items"),
	}

	res, err := WriteFile(path, msgs, WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, WriteResult{Added: 5}, res)
	first := readFile(t, path)

	res, err = WriteFile(path, msgs, WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, WriteResult{Kept: 5}, res)
	assert.Equal(t, first, readFile(t, path))
}

func TestWriteFileInvalid(t *testing.T) {
	tests := []struct {
		name string
		old  string
		want string
	}{
		{name: "invalid toml", old: "[\"Save\"\nother = \"\"\n", want: "extract: parse "},
		{name: "field not string", old: "[\"Save\"]\nother = 1\n", want: `message "Save": field "other" is not a string`},
		{name: "message not table", old: "count = 1\n", want: `message "count" is not a table`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "zh-CN.toml")
			require.NoError(t, os.WriteFile(path, []byte(tt.old), 0o644))

			res, err := WriteFile(path, []Message{text("Save")}, WriteOptions{})
			require.ErrorContains(t, err, tt.want)
			assert.Equal(t, WriteResult{}, res)
			assert.Equal(t, tt.old, readFile(t, path), "file must not change")
		})
	}
}

// fill 模拟翻译人员填写翻译：把 translations 里的译文写进 path 的 other 字段，
// 用 go-toml 重新编码（格式和 WriteFile 的不同）。
func fill(t *testing.T, path string, translations map[string]string) {
	t.Helper()
	var doc map[string]map[string]string
	require.NoError(t, toml.Unmarshal([]byte(readFile(t, path)), &doc))
	for id, s := range translations {
		require.Contains(t, doc, id)
		doc[id]["other"] = s
	}
	data, err := toml.Marshal(doc)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(path, data, 0o644))
}

// newTranslator 创建源语言 en、默认语言 zh-CN 的 Translator，并加载目录 dir 里的翻译文件。
func newTranslator(t *testing.T, dir string) *mlang.Translator {
	t.Helper()
	tr, err := mlang.New(mlang.Config{DefaultLanguage: "zh-CN", Languages: []string{"en", "zh-CN"}})
	require.NoError(t, err)
	require.NoError(t, tr.Load(os.DirFS(dir)))
	return tr
}

// TestWriteFileLoad 验证 Scan 和 WriteFile 生成的翻译文件能被 mlang.Translator 正确加载。
func TestWriteFileLoad(t *testing.T) {
	msgs, _, err := Scan("testdata/src")
	require.NoError(t, err)
	dir := t.TempDir()
	path := filepath.Join(dir, "zh-CN.toml")
	zh := mlang.WithLanguage(context.Background(), "zh-CN")
	en := mlang.WithLanguage(context.Background(), "en")

	// 刚提取的文件全是空值占位：能加载，翻译结果是原文
	_, err = WriteFile(path, msgs, WriteOptions{})
	require.NoError(t, err)
	content := readFile(t, path)
	assert.Contains(t, content, `["verb\u0004Open"]`)
	assert.Contains(t, content, `["\u0004Close"]`)
	assert.Equal(t, "Open", newTranslator(t, dir).TC(zh, "verb", "Open"))

	// 填上翻译后再提取一次，翻译要原样保留
	fill(t, path, map[string]string{
		"Article not found":               "找不到文章",
		"Version 2.0 is out. Update now.": "2.0 版已发布，请立即更新。",
		"verb\x04Open":                    "打开",
		"adjective\x04Open":               "开放的",
		"\x04Close":                       "关闭",
		"{{.Count}} items":                "{{.Count}} 件商品",
	})
	res, err := WriteFile(path, msgs, WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, WriteResult{Kept: len(msgs)}, res)

	tr := newTranslator(t, dir)
	tests := []struct {
		name string
		got  string
		want string
	}{
		{name: "T", got: tr.T(zh, "Article not found"), want: "找不到文章"},
		{name: "key with dots and spaces", got: tr.T(zh, "Version 2.0 is out. Update now."), want: "2.0 版已发布，请立即更新。"},
		{name: "TC", got: tr.TC(zh, "verb", "Open"), want: "打开"},
		{name: "TC another context", got: tr.TC(zh, "adjective", "Open"), want: "开放的"},
		{name: "TC empty context", got: tr.TC(zh, "", "Close"), want: "关闭"},
		{name: "FormatPlural", got: tr.FormatPlural(zh, 3, "{{.Count}} item", "{{.Count}} items"), want: "3 件商品"},
		{name: "untranslated", got: tr.T(zh, "Save"), want: "Save"},
		{name: "source language", got: tr.FormatPlural(en, 1, "{{.Count}} item", "{{.Count}} items"), want: "1 item"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, tt.got)
		})
	}
}
