package mlang

import (
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"sync"

	goi18n "github.com/nicksnyder/go-i18n/v2/i18n"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/text/language"
)

// Translator 翻译界面文本并协商请求的语言，底层是 go-i18n 的 Bundle。
// 可以被多个 goroutine 同时使用，Load 和翻译也可以并发。
type Translator struct {
	cfg       Config       // 已填充默认值
	sourceTag language.Tag // 源语言
	defLang   string       // 默认语言，规范化后的标签
	tags      []language.Tag
	langs     []string         // 支持的语言，和 tags 一一对应，规范化后的标签
	matcher   language.Matcher // accept_language 协商用，只匹配 tags
	vary      []string         // Middleware 写进响应头 Vary 的请求头名，由协商方式决定

	mu     sync.RWMutex
	bundle *goi18n.Bundle // 加载的翻译
	source *goi18n.Bundle // 不含任何消息，只用来按源语言渲染原文
}

// New 校验配置并创建 Translator，创建后还没有任何翻译，用 Load 加载。
func New(cfg Config) (*Translator, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	cfg.Negotiation = slices.Clone(cfg.Negotiation)
	// 配置已经校验过，下面的 MustParse 不会 panic
	t := &Translator{
		cfg:       cfg,
		sourceTag: language.MustParse(cfg.SourceLanguage),
		defLang:   language.MustParse(cfg.DefaultLanguage).String(),
	}
	for _, s := range cfg.Languages {
		if tag := language.MustParse(s); !slices.Contains(t.tags, tag) {
			t.tags = append(t.tags, tag)
			t.langs = append(t.langs, tag.String())
		}
	}
	t.matcher = language.NewMatcher(t.tags)
	t.vary = varyHeaders(cfg.Negotiation, cfg.Header)
	t.bundle = goi18n.NewBundle(t.sourceTag)
	t.source = goi18n.NewBundle(t.sourceTag)
	// 预先登记源语言和所有支持的语言：确认 go-i18n 有它们的复数规则，
	// 同时让翻译时当前语言精确匹配自己，不会被近似匹配到别的语言。
	for _, tag := range append([]language.Tag{t.sourceTag}, t.tags...) {
		if err := t.bundle.AddMessages(tag); err != nil {
			return nil, fmt.Errorf("mlang: language %q: %w", tag, err)
		}
	}
	return t, nil
}

// Languages 返回支持的语言（规范化后的 BCP 47 标签，如 zh-CN），顺序和配置一致。
func (t *Translator) Languages() []string {
	return slices.Clone(t.langs)
}

// Load 读取 fsys 根目录下名为 <语言>.toml 的文件，语言必须在 languages 里或等于 source_language，
// 其他文件和子目录忽略。翻译值为空字符串的消息视为没翻译，不加载。
//
// 可以多次调用，后加载的同 ID 消息覆盖先加载的。任何一个文件出错时返回错误，这次调用不加载任何文件。
func (t *Translator) Load(fsys fs.FS) error {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return fmt.Errorf("mlang: load: %w", err)
	}
	type file struct {
		tag  language.Tag
		msgs []*goi18n.Message
	}
	var files []file
	for _, e := range entries {
		lang, ok := strings.CutSuffix(e.Name(), ".toml")
		if e.IsDir() || !ok {
			continue
		}
		tag, ok := t.loadable(lang)
		if !ok {
			continue
		}
		msgs, err := parseFile(fsys, e.Name())
		if err != nil {
			return fmt.Errorf("mlang: load %s: %w", e.Name(), err)
		}
		files = append(files, file{tag: tag, msgs: msgs})
	}

	t.mu.Lock()
	defer t.mu.Unlock()
	for _, f := range files {
		// 语言在 New 里登记过，不会出错
		if err := t.bundle.AddMessages(f.tag, f.msgs...); err != nil {
			return fmt.Errorf("mlang: load: %w", err)
		}
	}
	return nil
}

// loadable 返回语言 lang 对应的标签，lang 不是源语言也不在 languages 里时返回 false。
func (t *Translator) loadable(lang string) (language.Tag, bool) {
	tag, err := language.Parse(lang)
	if err != nil {
		return language.Und, false
	}
	return tag, tag == t.sourceTag || slices.Contains(t.tags, tag)
}

// parseFile 解析 fsys 里的 TOML 翻译文件，去掉所有复数形式都为空的消息。
func parseFile(fsys fs.FS, name string) ([]*goi18n.Message, error) {
	buf, err := fs.ReadFile(fsys, name)
	if err != nil {
		return nil, err
	}
	msgs, err := goi18n.ParseMessageBytes(buf, toml.Unmarshal)
	if err != nil {
		return nil, err
	}
	// 空值的消息如果加进 Bundle，会把先加载的同 ID 翻译清掉，所以在这里去掉
	return slices.DeleteFunc(msgs, func(m *goi18n.Message) bool {
		return m.Zero == "" && m.One == "" && m.Two == "" && m.Few == "" && m.Many == "" && m.Other == ""
	}), nil
}
