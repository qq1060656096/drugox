package mlang

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestLanguageFromContext(t *testing.T) {
	tests := []struct {
		name     string
		ctx      context.Context
		wantLang string
		wantOK   bool
	}{
		{name: "nil ctx", ctx: nil},
		{name: "no language", ctx: context.Background()},
		{name: "empty language", ctx: WithLanguage(context.Background(), "")},
		{name: "with language", ctx: WithLanguage(context.Background(), "zh-CN"), wantLang: "zh-CN", wantOK: true},
		{
			name:     "inner overrides outer",
			ctx:      WithLanguage(WithLanguage(context.Background(), "en"), "zh-CN"),
			wantLang: "zh-CN",
			wantOK:   true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lang, ok := LanguageFromContext(tt.ctx)
			assert.Equal(t, tt.wantLang, lang)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestFromContext(t *testing.T) {
	tr := newTranslator(t, testConfig)
	tests := []struct {
		name   string
		ctx    context.Context
		want   *Translator
		wantOK bool
	}{
		{name: "nil ctx", ctx: nil},
		{name: "no translator", ctx: context.Background()},
		{name: "nil translator", ctx: WithTranslator(context.Background(), nil)},
		{name: "with translator", ctx: WithTranslator(context.Background(), tr), want: tr, wantOK: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := FromContext(tt.ctx)
			assert.Same(t, tt.want, got)
			assert.Equal(t, tt.wantOK, ok)
		})
	}
}

func TestPackageFuncs(t *testing.T) {
	tr := newTranslator(t, testConfig, os.DirFS("testdata"))
	bg := context.Background()
	tests := []struct {
		name       string
		ctx        context.Context
		wantT      string
		wantTC     string
		wantPlural string
	}{
		{
			name:  "no translator renders source",
			ctx:   bg,
			wantT: "Hello, Bob!", wantTC: "Open", wantPlural: "1 item",
		},
		{
			name:  "nil ctx renders source",
			ctx:   nil,
			wantT: "Hello, Bob!", wantTC: "Open", wantPlural: "1 item",
		},
		{
			name:  "language without translator renders source",
			ctx:   WithLanguage(bg, "zh-CN"),
			wantT: "Hello, Bob!", wantTC: "Open", wantPlural: "1 item",
		},
		{
			name:  "translator with language",
			ctx:   WithLanguage(WithTranslator(bg, tr), "zh-CN"),
			wantT: "你好，Bob！", wantTC: "打开", wantPlural: "1 件商品",
		},
		{
			name:  "translator uses default language",
			ctx:   WithTranslator(bg, tr),
			wantT: "你好，Bob！", wantTC: "打开", wantPlural: "1 件商品",
		},
		{
			name:  "translator with source language",
			ctx:   WithLanguage(WithTranslator(bg, tr), "en"),
			wantT: "Hello, Bob!", wantTC: "Open", wantPlural: "1 item",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantT, T(tt.ctx, "Hello, {{.Name}}!", map[string]any{"Name": "Bob"}))
			assert.Equal(t, tt.wantTC, TC(tt.ctx, "verb", "Open"))
			assert.Equal(t, tt.wantPlural, FormatPlural(tt.ctx, 1, "{{.Count}} item", "{{.Count}} items"))
		})
	}
}

// TestMustNew 验证 mustNew 用合法配置创建 Translator，配置不合法时 panic，panic 的值是 New 的错误。
func TestMustNew(t *testing.T) {
	assert.Equal(t, []string{"en"}, mustNew(Config{}).Languages())
	assert.PanicsWithError(t, `lang.negotiation[0]: mlang: unknown method "session"`, func() {
		mustNew(Config{Negotiation: []string{"session"}})
	})
}
