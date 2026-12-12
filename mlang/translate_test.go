package mlang

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestTranslate(t *testing.T) {
	tr := newTranslator(t, testConfig, os.DirFS("testdata"))
	tests := []struct {
		name string
		lang string // 为空时 ctx 里没有语言，用默认语言 zh-CN
		call func(ctx context.Context) string
		want string
	}{
		// T
		{
			name: "translated", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Save") }, want: "保存",
		},
		{
			name: "default language when ctx has none",
			call: func(ctx context.Context) string { return tr.T(ctx, "Save") }, want: "保存",
		},
		{
			name: "source language", lang: "en",
			call: func(ctx context.Context) string { return tr.T(ctx, "Save") }, want: "Save",
		},
		{
			name: "untranslated returns source", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Not in any file") }, want: "Not in any file",
		},
		{
			name: "empty translation returns source", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Delete") }, want: "Delete",
		},
		{
			name: "template data", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": "小明"})
			},
			want: "你好，小明！",
		},
		{
			name: "template data in source", lang: "en",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": "Bob"})
			},
			want: "Hello, Bob!",
		},
		{
			name: "template data untranslated", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Bye, {{.Name}}.", map[string]any{"Name": "Bob"})
			},
			want: "Bye, Bob.",
		},
		{
			name: "only first data used", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": "A"}, map[string]any{"Name": "B"})
			},
			want: "你好，A！",
		},
		{
			name: "key with dots", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Version 2.0 is out. Update now.") },
			want: "2.0 版已发布，请立即更新。",
		},
		{
			name: "key with spaces", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "  padded  text  ") }, want: "前后有空格",
		},
		{
			name: "key with templates", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Total: {{.Amount}} {{.Currency}}", map[string]any{"Amount": 9.5, "Currency": "CNY"})
			},
			want: "合计：9.5 CNY",
		},
		{
			name: "broken translation falls back to source", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.T(ctx, "Welcome, {{.Name}}", map[string]any{"Name": "Bob"})
			},
			want: "Welcome, Bob",
		},
		{
			name: "broken source returned as is", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Hi, {{.Name") }, want: "Hi, {{.Name",
		},
		{
			name: "empty text", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "") }, want: "",
		},
		{
			name: "source language file", lang: "en",
			call: func(ctx context.Context) string { return tr.T(ctx, "Log in") }, want: "Sign in",
		},
		{
			name: "untranslated uses source language file first", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Log in") }, want: "Sign in",
		},

		// TC
		{
			name: "context verb", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.TC(ctx, "verb", "Open") }, want: "打开",
		},
		{
			name: "context adjective", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.TC(ctx, "adjective", "Open") }, want: "开放的",
		},
		{
			name: "context untranslated", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.TC(ctx, "noun", "Open") }, want: "Open",
		},
		{
			name: "no context differs from context", lang: "zh-CN",
			call: func(ctx context.Context) string { return tr.T(ctx, "Open") }, want: "Open",
		},
		{
			name: "context in source language", lang: "en",
			call: func(ctx context.Context) string { return tr.TC(ctx, "verb", "Open") }, want: "Open",
		},
		{
			name: "context with data", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.TC(ctx, "greeting", "Hi, {{.Name}}", map[string]any{"Name": "Bob"})
			},
			want: "Hi, Bob",
		},

		// FormatPlural
		{
			name: "english one", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 1, "{{.Count}} item", "{{.Count}} items")
			},
			want: "1 item",
		},
		{
			name: "english other", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 2, "{{.Count}} item", "{{.Count}} items")
			},
			want: "2 items",
		},
		{
			name: "english zero is other", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 0, "{{.Count}} item", "{{.Count}} items")
			},
			want: "0 items",
		},
		{
			name: "chinese has only other for 1", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 1, "{{.Count}} item", "{{.Count}} items")
			},
			want: "1 件商品",
		},
		{
			name: "chinese has only other for 2", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 2, "{{.Count}} item", "{{.Count}} items")
			},
			want: "2 件商品",
		},
		{
			name: "english one from file", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 1, "{{.Count}} file", "{{.Count}} files")
			},
			want: "One file",
		},
		{
			name: "english other from file", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 3, "{{.Count}} file", "{{.Count}} files")
			},
			want: "3 files in total",
		},
		{
			name: "plural with data", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 2, "{{.Count}} new {{.Kind}}", "{{.Count}} new {{.Kind}}s", map[string]any{"Kind": "message"})
			},
			want: "2 new messages",
		},
		{
			name: "count overrides data", lang: "en",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 1, "{{.Count}} item", "{{.Count}} items", map[string]any{"Count": 99})
			},
			want: "1 item",
		},
		{
			name: "plural untranslated", lang: "zh-CN",
			call: func(ctx context.Context) string {
				return tr.FormatPlural(ctx, 2, "{{.Count}} user", "{{.Count}} users")
			},
			want: "2 users",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			if tt.lang != "" {
				ctx = WithLanguage(ctx, tt.lang)
			}
			assert.Equal(t, tt.want, tt.call(ctx))
		})
	}
}

func TestFormatPluralDoesNotModifyData(t *testing.T) {
	tr := newTranslator(t, testConfig)
	data := map[string]any{"Kind": "message"}
	got := tr.FormatPlural(WithLanguage(context.Background(), "en"), 2, "{{.Count}} {{.Kind}}", "{{.Count}} {{.Kind}}s", data)
	assert.Equal(t, "2 messages", got)
	assert.Equal(t, map[string]any{"Kind": "message"}, data)
}
