package mlang

import (
	"context"
	"maps"

	goi18n "github.com/nicksnyder/go-i18n/v2/i18n"
)

// ContextSeparator 是 TC 消息 ID 里语境和原文之间的分隔符（gettext 惯例），
// 在 TOML 翻译文件里写作 \u0004。
const ContextSeparator = "\x04"

// T 把 text 翻译成 ctx 里的语言（没有时用默认语言），再用 data 渲染模板。
// text 是原文，也是消息 ID；没有翻译或翻译为空时用原文。data 只用第一个。
func (t *Translator) T(ctx context.Context, text string, data ...map[string]any) string {
	return t.localize(ctx, &goi18n.Message{ID: text, Other: text}, nil, first(data))
}

// TC 和 T 一样，但带语境 msgctx，用来区分同一原文的不同意思，如 TC(ctx, "verb", "Open")。
// 消息 ID 是 msgctx + ContextSeparator + text。
func (t *Translator) TC(ctx context.Context, msgctx, text string, data ...map[string]any) string {
	return t.localize(ctx, &goi18n.Message{ID: msgctx + ContextSeparator + text, Other: text}, nil, first(data))
}

// FormatPlural 按数量 n 和当前语言的复数规则翻译：one 是单数原文，other 是复数原文，消息 ID 是 other。
// 模板数据里会加上 Count（值为 n，覆盖 data 里的同名项），不修改调用方的 map。
func (t *Translator) FormatPlural(ctx context.Context, n int, one, other string, data ...map[string]any) string {
	d := maps.Clone(first(data))
	if d == nil {
		d = make(map[string]any, 1)
	}
	d["Count"] = n
	return t.localize(ctx, &goi18n.Message{ID: other, One: one, Other: other}, n, d)
}

// localize 按 ctx 里的语言翻译 m 并渲染模板，count 不为 nil 时按它选择复数形式。
//
// 查找顺序是 go-i18n 的：当前语言的翻译 → 源语言翻译文件里的同 ID 消息 → m 本身（原文），
// "消息没找到"不算错误。翻译的模板渲染失败时改用原文渲染，原文也渲染失败时原样返回 m.Other。
func (t *Translator) localize(ctx context.Context, m *goi18n.Message, count any, data map[string]any) string {
	lc := &goi18n.LocalizeConfig{DefaultMessage: m, PluralCount: count}
	if data != nil {
		lc.TemplateData = data
	}
	lang, ok := LanguageFromContext(ctx)
	if !ok {
		lang = t.defLang
	}

	t.mu.RLock()
	s, err := goi18n.NewLocalizer(t.bundle, lang).Localize(lc)
	t.mu.RUnlock()
	// 没找到消息时 go-i18n 返回原文渲染的结果，缺少某个复数形式时返回 other 的翻译，
	// 同时带着错误，这些结果都可以用；只有结果为空（模板渲染失败）时才改用原文
	if err == nil || s != "" {
		return s
	}
	if s, err := goi18n.NewLocalizer(t.source, t.cfg.SourceLanguage).Localize(lc); err == nil || s != "" {
		return s
	}
	return m.Other
}

// first 返回 data 的第一个元素，没有时返回 nil。
func first(data []map[string]any) map[string]any {
	if len(data) == 0 {
		return nil
	}
	return data[0]
}
