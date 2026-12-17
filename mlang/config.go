package mlang

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"golang.org/x/text/language"
)

// 可以在配置里使用的语言协商方式名。
const (
	negotiationQuery          = "query"
	negotiationCookie         = "cookie"
	negotiationHeader         = "header"
	negotiationAcceptLanguage = "accept_language"
)

// 配置的默认值。
const (
	defaultSourceLanguage = "en"
	defaultQueryParam     = "lang"
	defaultCookie         = "lang"
	defaultHeader         = "X-Language"
)

// defaultNegotiation 是默认的协商顺序。
var defaultNegotiation = []string{
	negotiationQuery, negotiationCookie, negotiationHeader, negotiationAcceptLanguage,
}

// Config 是翻译和语言协商配置。语言都用 BCP 47 标签，如 en、zh-CN。
type Config struct {
	// SourceLanguage 是代码里原文的语言，默认 en。
	SourceLanguage string `mapstructure:"source_language"`
	// DefaultLanguage 是协商不出语言时使用的语言，默认等于 SourceLanguage。
	DefaultLanguage string `mapstructure:"default_language"`
	// Languages 是支持的语言，必须包含 DefaultLanguage，默认只有 DefaultLanguage。
	Languages []string `mapstructure:"languages"`
	// Negotiation 是按顺序尝试的协商方式：query、cookie、header、accept_language，
	// 为空时就是这个顺序。
	Negotiation []string `mapstructure:"negotiation"`
	// QueryParam 是 query 方式使用的查询参数名，默认 lang。
	QueryParam string `mapstructure:"query_param"`
	// Cookie 是 cookie 方式使用的 cookie 名，默认 lang。
	Cookie string `mapstructure:"cookie"`
	// Header 是 header 方式使用的请求头名，默认 X-Language。
	Header string `mapstructure:"header"`
}

// withDefaults 返回填好默认值的配置副本，不修改 c。
func (c Config) withDefaults() Config {
	c.SourceLanguage = cmp.Or(c.SourceLanguage, defaultSourceLanguage)
	c.DefaultLanguage = cmp.Or(c.DefaultLanguage, c.SourceLanguage)
	if len(c.Languages) == 0 {
		c.Languages = []string{c.DefaultLanguage}
	}
	if len(c.Negotiation) == 0 {
		c.Negotiation = defaultNegotiation
	}
	c.QueryParam = cmp.Or(c.QueryParam, defaultQueryParam)
	c.Cookie = cmp.Or(c.Cookie, defaultCookie)
	c.Header = cmp.Or(c.Header, defaultHeader)
	return c
}

// Validate 填充默认值后校验配置：语言标签都能被 language.Parse 解析，
// default_language 在 languages 里，协商方式名合法。所有错误用 errors.Join 一次返回，每条以配置路径开头，
// 如 lang.default_language: mlang: "fr" is not in languages。
func (c Config) Validate() error {
	c = c.withDefaults()
	var errs []error
	if _, err := language.Parse(c.SourceLanguage); err != nil {
		errs = append(errs, fmt.Errorf("lang.source_language: mlang: invalid language %q: %w", c.SourceLanguage, err))
	}
	def, defErr := language.Parse(c.DefaultLanguage)
	if defErr != nil {
		errs = append(errs, fmt.Errorf("lang.default_language: mlang: invalid language %q: %w", c.DefaultLanguage, defErr))
	}
	tags := make([]language.Tag, 0, len(c.Languages))
	for i, s := range c.Languages {
		tag, err := language.Parse(s)
		if err != nil {
			errs = append(errs, fmt.Errorf("lang.languages[%d]: mlang: invalid language %q: %w", i, s, err))
			continue
		}
		tags = append(tags, tag)
	}
	// 按解析后的标签比较，zh-cn 和 zh-CN 算同一种语言
	if defErr == nil && !slices.Contains(tags, def) {
		errs = append(errs, fmt.Errorf("lang.default_language: mlang: %q is not in languages", c.DefaultLanguage))
	}
	for i, name := range c.Negotiation {
		if !slices.Contains(defaultNegotiation, name) {
			errs = append(errs, fmt.Errorf("lang.negotiation[%d]: mlang: unknown method %q", i, name))
		}
	}
	return errors.Join(errs...)
}
