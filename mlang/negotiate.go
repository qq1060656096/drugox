package mlang

import (
	"net/http"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// Negotiate 按配置的协商顺序确定请求 r 的语言，返回第一个命中的；都没命中时返回默认语言。
//
// query、cookie、header 的值必须是 languages 里的语言（大小写不敏感，zh_CN 也算 zh-CN）才算命中；
// accept_language 用 language.Matcher 在 languages 里找最接近的语言，
// 如 Accept-Language: zh-Hans-CN 命中 zh-CN。返回的都是 Languages 里的值。
func (t *Translator) Negotiate(r *http.Request) string {
	for _, method := range t.cfg.Negotiation {
		if lang, ok := t.negotiate(method, r); ok {
			return lang
		}
	}
	return t.defLang
}

// Middleware 返回协商语言的 HTTP 中间件：用 Negotiate 确定语言，把语言和 t 放进 ctx
// （用 LanguageFromContext、FromContext 取，包级 T、TC、FormatPlural 直接可用），
// 并设置响应头 Content-Language。
//
// 响应内容随协商用到的请求头变化，所以同时在响应头 Vary 里列出它们，避免缓存把一种语言的响应
// 返回给别的语言：cookie 列 Cookie，header 列配置的请求头（默认 X-Language），
// accept_language 列 Accept-Language；query 在 URL 里，本来就是缓存 key 的一部分，不用列。
// Vary 里已有的（不区分大小写）不重复加，Vary 为 * 时不加。
func (t *Translator) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lang := t.Negotiate(r)
		ctx := WithLanguage(WithTranslator(r.Context(), t), lang)
		h := w.Header()
		h.Set("Content-Language", lang)
		addVary(h, t.vary)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// varyHeaders 返回协商方式 methods 用到的请求头名，按 methods 的顺序；header 方式用请求头 header。
func varyHeaders(methods []string, header string) []string {
	var names []string
	for _, method := range methods {
		switch method {
		case negotiationCookie:
			names = append(names, "Cookie")
		case negotiationHeader:
			names = append(names, http.CanonicalHeaderKey(header))
		case negotiationAcceptLanguage:
			names = append(names, "Accept-Language")
		}
	}
	return names
}

// addVary 把 names 加进响应头 h 的 Vary：已经列出的（不区分大小写）不重复加，Vary 里有 * 时不加。
func addVary(h http.Header, names []string) {
	var listed []string
	for _, v := range h.Values("Vary") {
		for field := range strings.SplitSeq(v, ",") {
			listed = append(listed, strings.TrimSpace(field))
		}
	}
	if slices.Contains(listed, "*") {
		return
	}
	for _, name := range names {
		if !slices.ContainsFunc(listed, func(s string) bool { return strings.EqualFold(s, name) }) {
			h.Add("Vary", name)
			listed = append(listed, name)
		}
	}
}

// negotiate 用协商方式 method 从 r 里确定语言。
func (t *Translator) negotiate(method string, r *http.Request) (string, bool) {
	switch method {
	case negotiationQuery:
		return t.lookup(r.URL.Query().Get(t.cfg.QueryParam))
	case negotiationCookie:
		c, err := r.Cookie(t.cfg.Cookie)
		if err != nil {
			return "", false
		}
		return t.lookup(c.Value)
	case negotiationHeader:
		return t.lookup(r.Header.Get(t.cfg.Header))
	case negotiationAcceptLanguage:
		return t.match(r.Header.Get("Accept-Language"))
	}
	return "", false
}

// lookup 返回 s 对应的支持语言，s 不是合法的语言标签或不在 languages 里时返回 false。
func (t *Translator) lookup(s string) (string, bool) {
	tag, err := language.Parse(s)
	if err != nil {
		return "", false
	}
	if i := slices.Index(t.tags, tag); i >= 0 {
		return t.langs[i], true
	}
	return "", false
}

// match 在 languages 里找和 Accept-Language 头 accept 最匹配的语言，一个都不匹配时返回 false。
func (t *Translator) match(accept string) (string, bool) {
	if accept == "" {
		return "", false
	}
	tags, _, err := language.ParseAcceptLanguage(accept)
	if err != nil || len(tags) == 0 {
		return "", false
	}
	_, i, conf := t.matcher.Match(tags...)
	if conf == language.No {
		return "", false
	}
	return t.langs[i], true
}
