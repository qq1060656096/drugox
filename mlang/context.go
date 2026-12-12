package mlang

import "context"

// 保存在 ctx 里的 key。
type (
	langKey       struct{}
	translatorKey struct{}
)

// fallback 是 ctx 里没有 Translator 时使用的 Translator：默认配置（源语言 en），
// 不加载任何翻译，所以总是按原文渲染。
var fallback = mustNew(Config{})

// mustNew 同 New，出错时 panic；只用于包初始化时创建 fallback，默认配置不会出错。
func mustNew(cfg Config) *Translator {
	t, err := New(cfg)
	if err != nil {
		panic(err)
	}
	return t
}

// WithLanguage 返回带上当前语言 lang 的新 ctx。不校验 lang。
func WithLanguage(ctx context.Context, lang string) context.Context {
	return context.WithValue(ctx, langKey{}, lang)
}

// LanguageFromContext 返回 ctx 里通过 WithLanguage 保存的语言。
// ctx 为 nil、没有语言或语言为空字符串时返回 false。
func LanguageFromContext(ctx context.Context) (string, bool) {
	if ctx == nil {
		return "", false
	}
	lang, _ := ctx.Value(langKey{}).(string)
	return lang, lang != ""
}

// WithTranslator 返回带上 Translator 的新 ctx，包级函数 T、TC、FormatPlural 用它翻译。
func WithTranslator(ctx context.Context, t *Translator) context.Context {
	return context.WithValue(ctx, translatorKey{}, t)
}

// FromContext 返回 ctx 里通过 WithTranslator 保存的 Translator。
// ctx 为 nil、没有 Translator 或 Translator 为 nil 时返回 false。
func FromContext(ctx context.Context) (*Translator, bool) {
	if ctx == nil {
		return nil, false
	}
	t, _ := ctx.Value(translatorKey{}).(*Translator)
	return t, t != nil
}

// T 用 ctx 里的 Translator 调用 Translator.T；ctx 里没有 Translator 时按原文渲染模板。
func T(ctx context.Context, text string, data ...map[string]any) string {
	return from(ctx).T(ctx, text, data...)
}

// TC 用 ctx 里的 Translator 调用 Translator.TC；ctx 里没有 Translator 时按原文渲染模板。
func TC(ctx context.Context, msgctx, text string, data ...map[string]any) string {
	return from(ctx).TC(ctx, msgctx, text, data...)
}

// FormatPlural 用 ctx 里的 Translator 调用 Translator.FormatPlural；ctx 里没有 Translator 时
// 按英文复数规则选择 one 或 other 并渲染模板。
func FormatPlural(ctx context.Context, n int, one, other string, data ...map[string]any) string {
	return from(ctx).FormatPlural(ctx, n, one, other, data...)
}

// from 返回 ctx 里的 Translator，没有时返回 fallback。
func from(ctx context.Context) *Translator {
	if t, ok := FromContext(ctx); ok {
		return t
	}
	return fallback
}
