package extract

import (
	"fmt"
	"go/token"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// summary 是测试里用来比较的 Message，位置只保留 "相对路径:行号"。
type summary struct {
	ID, Context, One, Other string
	Pos                     []string
}

// summarize 把 msgs 转成 summary，路径相对 root。
func summarize(t *testing.T, root string, msgs []Message) []summary {
	t.Helper()
	var out []summary
	for _, m := range msgs {
		s := summary{ID: m.ID, Context: m.Context, One: m.One, Other: m.Other}
		for _, p := range m.Positions {
			s.Pos = append(s.Pos, relPos(t, root, p))
		}
		out = append(out, s)
	}
	return out
}

// warningLines 把 warnings 转成 "相对路径:行号: 说明"，路径相对 root。
func warningLines(t *testing.T, root string, warnings []Warning) []string {
	t.Helper()
	var out []string
	for _, w := range warnings {
		out = append(out, relPos(t, root, w.Pos)+": "+w.Msg)
	}
	return out
}

// relPos 返回 "相对 root 的路径:行号"。
func relPos(t *testing.T, root string, p token.Position) string {
	t.Helper()
	rel, err := filepath.Rel(root, p.Filename)
	require.NoError(t, err)
	return fmt.Sprintf("%s:%d", filepath.ToSlash(rel), p.Line)
}

func TestScan(t *testing.T) {
	msgs, warnings, err := Scan("testdata/src")
	require.NoError(t, err)

	// vendor、testdata、.hidden、_skip 目录和 _test.go、_draft.go 里的文本都不提取
	assert.Equal(t, []summary{
		{ID: "\x04Close", Other: "Close", Pos: []string{"internal/module/user/user.go:12"}},
		{ID: "Article not found", Other: "Article not found", Pos: []string{
			"internal/module/article/handler.go:16",
			"internal/module/user/user.go:14",
		}},
		{ID: "Save", Other: "Save", Pos: []string{
			"internal/module/article/handler.go:21",
			"internal/module/user/user.go:13",
			"main.go:12",
		}},
		{ID: "Version 2.0 is out. Update now.", Other: "Version 2.0 is out. Update now.", Pos: []string{
			"internal/module/article/handler.go:19",
		}},
		{ID: "adjective\x04Open", Context: "adjective", Other: "Open", Pos: []string{"internal/module/user/user.go:11"}},
		{ID: "verb\x04Open", Context: "verb", Other: "Open", Pos: []string{"internal/module/article/handler.go:17"}},
		{ID: "{{.Count}} items", One: "{{.Count}} item", Other: "{{.Count}} items", Pos: []string{
			"internal/module/article/handler.go:18",
		}},
	}, summarize(t, "testdata/src", msgs))
	assert.Equal(t, []string{"main.go:13: mlang.T: text is not a string literal"}, warningLines(t, "testdata/src", warnings))
}

func TestScanCalls(t *testing.T) {
	tests := []struct {
		name     string
		src      string // 函数体，从第 4 行开始
		want     []summary
		warnings []string
	}{
		{
			name: "package function",
			src:  `mlang.T(ctx, "Article not found")`,
			want: []summary{{ID: "Article not found", Other: "Article not found", Pos: []string{"x.go:4"}}},
		},
		{
			name: "method with data",
			src:  `tr.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": name})`,
			want: []summary{{ID: "Hello, {{.Name}}!", Other: "Hello, {{.Name}}!", Pos: []string{"x.go:4"}}},
		},
		{
			name: "escape sequences",
			src:  `tr.T(ctx, "Tab\there \u00e9 \"quoted\"")`,
			want: []summary{{ID: "Tab\there é \"quoted\"", Other: "Tab\there é \"quoted\"", Pos: []string{"x.go:4"}}},
		},
		{
			name: "raw string",
			src:  "tr.T(ctx, `C:\\temp\\{{.Name}}`)",
			want: []summary{{ID: `C:\temp\{{.Name}}`, Other: `C:\temp\{{.Name}}`, Pos: []string{"x.go:4"}}},
		},
		{
			name: "concatenation",
			src:  "mlang.T(ctx, \"Version 2.0 \" + (`is out. ` + \"Update now.\"))",
			want: []summary{{ID: "Version 2.0 is out. Update now.", Other: "Version 2.0 is out. Update now.", Pos: []string{"x.go:4"}}},
		},
		{
			name: "context",
			src:  `mlang.TC(ctx, "verb", "Open")`,
			want: []summary{{ID: "verb\x04Open", Context: "verb", Other: "Open", Pos: []string{"x.go:4"}}},
		},
		{
			name: "empty context",
			src:  `tr.TC(ctx, "", "Close")`,
			want: []summary{{ID: "\x04Close", Other: "Close", Pos: []string{"x.go:4"}}},
		},
		{
			name: "plural",
			src:  `mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")`,
			want: []summary{{ID: "{{.Count}} items", One: "{{.Count}} item", Other: "{{.Count}} items", Pos: []string{"x.go:4"}}},
		},
		{
			name: "same text merged",
			src:  "mlang.T(ctx, \"Save\")\ntr.T(ctx, \"Save\")",
			want: []summary{{ID: "Save", Other: "Save", Pos: []string{"x.go:4", "x.go:5"}}},
		},
		{
			name: "text and plural merged",
			src:  "mlang.T(ctx, \"{{.Count}} items\")\nlang.FormatPlural(ctx, n, \"{{.Count}} item\", \"{{.Count}} items\")",
			want: []summary{{ID: "{{.Count}} items", One: "{{.Count}} item", Other: "{{.Count}} items", Pos: []string{"x.go:4", "x.go:5"}}},
		},
		{
			name: "nested call sorted by ID",
			src:  `mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": mlang.T(ctx, "Guest")})`,
			want: []summary{
				{ID: "Guest", Other: "Guest", Pos: []string{"x.go:4"}},
				{ID: "Hello, {{.Name}}!", Other: "Hello, {{.Name}}!", Pos: []string{"x.go:4"}},
			},
		},
		{
			name:     "variable text",
			src:      `mlang.T(ctx, msg)`,
			warnings: []string{"x.go:4: mlang.T: text is not a string literal"},
		},
		{
			name:     "number literal",
			src:      `mlang.T(ctx, 42)`,
			warnings: []string{"x.go:4: mlang.T: text is not a string literal"},
		},
		{
			name:     "concatenation with variable",
			src:      `mlang.T(ctx, "Hello, " + name)`,
			warnings: []string{"x.go:4: mlang.T: text is not a string literal"},
		},
		{
			name:     "concatenation starting with variable",
			src:      `mlang.T(ctx, name + ", welcome")`,
			warnings: []string{"x.go:4: mlang.T: text is not a string literal"},
		},
		{
			name:     "binary operator other than plus",
			src:      `mlang.T(ctx, "Yes" - "No")`,
			warnings: []string{"x.go:4: mlang.T: text is not a string literal"},
		},
		{
			name:     "constant context",
			src:      `tr.TC(ctx, verbCtx, "Open")`,
			warnings: []string{"x.go:4: tr.TC: msgctx is not a string literal"},
		},
		{
			name:     "variable singular",
			src:      `tr.FormatPlural(ctx, n, one, "{{.Count}} items")`,
			warnings: []string{"x.go:4: tr.FormatPlural: one is not a string literal"},
		},
		{
			name:     "empty text",
			src:      `mlang.T(ctx, "")`,
			warnings: []string{"x.go:4: mlang.T: text is empty"},
		},
		{
			name:     "empty plural",
			src:      `mlang.FormatPlural(ctx, n, "item", "")`,
			warnings: []string{"x.go:4: mlang.FormatPlural: other is empty"},
		},
		{
			name: "ignored calls",
			src: `T(ctx, "Unqualified")
s.T()
mlang.TC(ctx, "Open")
mlang.Translate(ctx, "Other method")
fmt.Sprintf("%d", 1)`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			src := "package p\n\nfunc f() {\n" + tt.src + "\n}\n"
			require.NoError(t, os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o644))

			msgs, warnings, err := Scan(dir)
			require.NoError(t, err)
			assert.Equal(t, tt.want, summarize(t, dir, msgs))
			assert.Equal(t, tt.warnings, warningLines(t, dir, warnings))
		})
	}
}

func TestScanError(t *testing.T) {
	tests := []struct {
		name string
		root func(t *testing.T) string
	}{
		{
			name: "missing root",
			root: func(t *testing.T) string { return filepath.Join(t.TempDir(), "missing") },
		},
		{
			name: "syntax error",
			root: func(t *testing.T) string {
				dir := t.TempDir()
				require.NoError(t, os.WriteFile(filepath.Join(dir, "x.go"), []byte("package p\n\nfunc {\n"), 0o644))
				return dir
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			msgs, warnings, err := Scan(tt.root(t))
			require.ErrorContains(t, err, "extract: ")
			assert.Nil(t, msgs)
			assert.Nil(t, warnings)
		})
	}
}

func TestWarningString(t *testing.T) {
	w := Warning{Pos: token.Position{Filename: "main.go", Line: 13, Column: 15}, Msg: "mlang.T: text is not a string literal"}
	assert.Equal(t, "main.go:13:15: mlang.T: text is not a string literal", w.String())
}
