// Package mlang 照 Drupal 的做法翻译界面文本：代码里直接写原文，原文就是消息 ID，
// 没有翻译时原样输出；支持带语境的翻译和复数；按配置顺序协商请求的语言；
// 翻译文件可以来自多个地方，后加载的覆盖先加载的。底层是 go-i18n。
//
// 本包只翻译界面文本，不做内容（数据）多语言，翻译也不存数据库。
//
// # 和 Drupal 的对应关系
//
//	Drupal                                         drugox
//	t('Hello @name', ['@name' => $n])              T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": n})
//	t('Open', [], ['context' => 'verb'])           TC(ctx, "verb", "Open")
//	formatPlural($n, '1 item', '@count items')     FormatPlural(ctx, n, "1 item", "{{.Count}} items")
//	TranslationManager::addTranslator()            多次调用 Translator.Load，后加载的覆盖先加载的
//	语言协商插件（URL、session、browser……）        配置 negotiation：query、cookie、header、accept_language
//
// 占位符用 Go 模板语法（text/template），数据用 map[string]any 传入。
//
// # 原文用英文写
//
// 代码里的原文统一用英文（源语言，配置 source_language，默认 en），其他语言放翻译文件里。
// 原文就是消息 ID，改了原文就是另一条消息，原来的翻译不再生效，需要重新翻译。
// 业务代码在请求链路里统一用包级函数 T、TC、FormatPlural，它们从 ctx 取 Translator，
// 原文写成字符串字面量，方便 mlang/extract 扫描提取：
//
//	http.Error(w, mlang.T(ctx, "Article not found"), http.StatusNotFound)
//	mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": user.Name})
//	mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")
//
// ctx 里没有 Translator 时（比如单元测试、后台任务），包级函数按原文渲染模板，复数按英文规则。
//
// # 翻译文件
//
// 每种语言一个 TOML 文件，文件名就是语言标签，如 zh-CN.toml。表名是消息 ID（加引号，
// 原文里的 "."、空格、"{{" 都可以原样写），字段是 CLDR 复数形式 zero、one、two、few、many、other，
// 普通文本只写 other：
//
//	["Hello, {{.Name}}!"]
//	other = "你好，{{.Name}}！"
//
//	["verb\u0004Open"]
//	other = "打开"
//
//	["{{.Count}} items"]
//	one = "{{.Count}} item"
//	other = "{{.Count}} 件商品"
//
// 翻译值为空字符串视为没翻译，回落到原文，也不会覆盖先加载的翻译。mlang/extract 给新文本写空值占位，
// 翻译人员填上即可。
//
// Translator.Load 只读 fs.FS 根目录下的 <语言>.toml，语言必须在 languages 里或等于 source_language，
// 其他文件和子目录忽略。可以多次调用，后加载的同 ID 消息覆盖先加载的，一般按"框架 → 模块 → 项目"
// 的顺序加载，项目的翻译最后加载。嵌入的翻译目录用 fs.Sub 把根目录定位到翻译目录：
//
//	//go:embed translations
//	var translations embed.FS
//
//	sub, _ := fs.Sub(translations, "translations")
//	err := tr.Load(sub)
//
// 源语言的翻译文件（如 en.toml）不需要生成，只在想改原文措辞时手写；
// 其他语言缺少某条翻译时，也会先用源语言文件里的措辞，再用原文。
//
// # 带语境的翻译
//
// 同一个原文在不同地方意思不同时用 TC 加语境，如 "Open" 作动词是"打开"，作形容词是"开放的"。
// 消息 ID 是语境 + ContextSeparator（"\x04"）+ 原文，这是 gettext 的惯例。
// "\x04" 是不可见的控制字符，在 TOML 里写在双引号字符串中的转义 \u0004：
//
//	["verb\u0004Open"]
//	other = "打开"
//
//	["adjective\u0004Open"]
//	other = "开放的"
//
// # 复数
//
// FormatPlural 的消息 ID 是复数原文（other），one 是单数原文。模板数据里自动加上 Count（值为 n）。
// 每种语言需要哪些复数形式由 CLDR 规则决定：英文 1 用 one，其他用 other；中文只有 other，
// 翻译文件里 one 可以留空。
//
// # 语言协商
//
// 当前语言按配置的协商顺序确定，第一个命中的生效，都没命中用 default_language：
//
//	query            查询参数，如 ?lang=zh-CN
//	cookie           cookie，如 lang=zh-CN
//	header           请求头，如 X-Language: zh-CN
//	accept_language  Accept-Language 头，用 golang.org/x/text/language 的 Matcher 找最接近的语言
//
// 协商结果只会是 languages 里的语言。Translator.Middleware 把协商出的语言和 Translator 放进 ctx，
// 设置响应头 Content-Language，并在响应头 Vary 里列出协商用到的请求头（cookie 列 Cookie，
// header 列配置的请求头，accept_language 列 Accept-Language），避免缓存串语言。
// 不在请求链路里时，用 WithLanguage、WithTranslator 自己放进 ctx。
//
// # 配置
//
//	lang:
//	  source_language: en            # 代码里原文的语言，默认 en
//	  default_language: zh-CN        # 协商不出来时用，默认等于 source_language
//	  languages: [en, zh-CN]         # 支持的语言（BCP 47），必须包含 default_language
//	  negotiation: [query, cookie, header, accept_language]  # 默认就是这个顺序
//	  query_param: lang              # 默认 lang
//	  cookie: lang                   # 默认 lang
//	  header: X-Language             # 默认 X-Language
//
//	var cfg mlang.Config
//	if err := src.Decode("lang", &cfg); err != nil {
//		return err
//	}
//	tr, err := mlang.New(cfg)
//	if err != nil {
//		return err
//	}
//	if err := tr.Load(translationsFS); err != nil {
//		return err
//	}
//	r.Use(tr.Middleware)
package mlang
