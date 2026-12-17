package extract

import (
	"context"
	"errors"
	"io/fs"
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
			name: "keep entries not in code",
			old:  "[\"Not Found\"]\nother = \"找不到\"\n\n[\"Old\"]\nother = \"旧的\"\n",
			msgs: []Message{text("Save")},
			opts: WriteOptions{Prune: true, Keep: func(id string) bool { return id == "Not Found" }},
			want: `["Not Found"]
other = "找不到"

["Save"]
other = ""
`,
			wantRes: WriteResult{Added: 1, Kept: 1, Obsolete: 1, Pruned: 1},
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

// TestWriteFileControlCharacters 验证 ID 里的控制字符写成 TOML 转义，文件能解析回原来的 ID。
func TestWriteFileControlCharacters(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zh-CN.toml")
	id := "Back\bspace, form\ffeed, CR\r\nLF"
	res, err := WriteFile(path, []Message{text(id)}, WriteOptions{})
	require.NoError(t, err)
	assert.Equal(t, WriteResult{Added: 1}, res)

	content := readFile(t, path)
	assert.Equal(t, `["Back\bspace, form\ffeed, CR\r\nLF"]`+"\nother = \"\"\n", content)
	var doc map[string]map[string]string
	require.NoError(t, toml.Unmarshal([]byte(content), &doc))
	assert.Equal(t, map[string]map[string]string{id: {"other": ""}}, doc)
}

// TestWriteFileIOError 验证读写文件出错时返回错误，不留下文件和临时文件。
func TestWriteFileIOError(t *testing.T) {
	t.Run("path is a directory", func(t *testing.T) {
		dir := t.TempDir()
		res, err := WriteFile(dir, []Message{text("Save")}, WriteOptions{})
		require.ErrorContains(t, err, "extract: read "+dir+": ")
		assert.Equal(t, WriteResult{}, res)
	})

	if os.Geteuid() == 0 {
		t.Skip("skip: root ignores directory permissions")
	}
	tests := []struct {
		name string
		rel  string // 翻译文件相对只读目录的路径
	}{
		{name: "cannot create directory", rel: "translations/zh-CN.toml"},
		{name: "cannot create temp file", rel: "zh-CN.toml"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ro := t.TempDir()
			require.NoError(t, os.Chmod(ro, 0o555))
			t.Cleanup(func() { _ = os.Chmod(ro, 0o755) })

			res, err := WriteFile(filepath.Join(ro, tt.rel), []Message{text("Save")}, WriteOptions{})
			require.ErrorContains(t, err, "extract: ")
			assert.ErrorIs(t, err, os.ErrPermission)
			assert.Equal(t, WriteResult{}, res)
			assert.Empty(t, fileNames(t, ro), "nothing should be left behind")
		})
	}
}

// errTempFile 是 faultyFile 注入的错误。
var errTempFile = errors.New("temp file failure")

// faultyFile 包装真实的临时文件，在 failOn 指定的那一步（write、chmod、close）返回 errTempFile。
// close 出错时也先关闭真实文件，测试结束后不留打开的文件。
type faultyFile struct {
	*os.File
	failOn string
}

func (f faultyFile) Write(b []byte) (int, error) {
	if f.failOn == "write" {
		return 0, errTempFile
	}
	return f.File.Write(b)
}

func (f faultyFile) Chmod(mode fs.FileMode) error {
	if f.failOn == "chmod" {
		return errTempFile
	}
	return f.File.Chmod(mode)
}

func (f faultyFile) Close() error {
	err := f.File.Close()
	if f.failOn == "close" {
		return errTempFile
	}
	return err
}

// TestWriteFileTempFileError 验证写临时文件的任何一步出错时返回错误，原文件不变，临时文件被删除。
func TestWriteFileTempFileError(t *testing.T) {
	for _, step := range []string{"write", "chmod", "close"} {
		t.Run(step, func(t *testing.T) {
			orig := createTemp
			t.Cleanup(func() { createTemp = orig })
			createTemp = func(dir, pattern string) (tempFile, error) {
				f, err := os.CreateTemp(dir, pattern)
				if err != nil {
					return nil, err
				}
				return faultyFile{File: f, failOn: step}, nil
			}

			dir := t.TempDir()
			path := filepath.Join(dir, "zh-CN.toml")
			old := "[Save]\nother = \"保存\"\n"
			require.NoError(t, os.WriteFile(path, []byte(old), 0o644))

			res, err := WriteFile(path, []Message{text("Save"), text("Cancel")}, WriteOptions{})
			require.ErrorIs(t, err, errTempFile)
			assert.EqualError(t, err, "extract: temp file failure")
			assert.Equal(t, WriteResult{}, res)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			assert.Equal(t, old, string(got), "the original file is unchanged")
			assert.Equal(t, []string{"zh-CN.toml"}, fileNames(t, dir), "the temp file is removed")
		})
	}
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
