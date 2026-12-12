# mlang

简体中文 | [English](README.en.md)

`mlang` 包照 Drupal 的 `t()` 翻译界面文本：代码里直接写英文原文，原文就是消息 ID，没有翻译时原样输出；支持带语境的翻译和复数；按配置的顺序协商请求的语言；翻译文件可以来自多个地方，后加载的覆盖先加载的。底层是 [go-i18n](https://github.com/nicksnyder/go-i18n)。

```go
import "github.com/qq1060656096/drugox/mlang"
```

业务代码只用三个函数，都从 ctx 取翻译器和当前语言：

| 函数 | 用途 | Drupal |
| --- | --- | --- |
| `T(ctx, text, data...)` | 翻译一段文本 | `t()` |
| `TC(ctx, msgctx, text, data...)` | 带语境翻译，区分同一原文的不同意思 | `t()` 的 `context` 选项 |
| `FormatPlural(ctx, n, one, other, data...)` | 按数量选单数或复数 | `formatPlural()` |

子包 `mlang/extract` 扫描源码，把要翻译的文本合并进翻译文件，见[提取翻译文本](#提取翻译文本)。

本包只翻译界面文本（按钮、提示、错误信息……），不做内容（数据）多语言，翻译也不存数据库。

## 特点

- **原文就是消息 ID**：不用起 `menu.save` 这样的 key，直接写 `mlang.T(ctx, "Save")`；没有翻译或翻译为空时输出原文，页面上不会出现 key 或空白。
- **从 ctx 取翻译器和语言**：中间件协商出语言后放进 ctx，业务代码只传 ctx；ctx 里没有翻译器时（单元测试、后台任务）按原文输出，不会 panic。
- **语境和复数**：`TC` 区分同一原文的不同意思；`FormatPlural` 按 CLDR 复数规则选形式，各语言的规则都内置。
- **翻译分层覆盖**：框架、模块、项目各带一份翻译，`Load` 多次调用，后加载的覆盖先加载的；空值不覆盖。
- **可配置的语言协商**：query、cookie、请求头、`Accept-Language` 按配置顺序尝试，结果只会是支持的语言；自动设置 `Content-Language` 和 `Vary`，避免缓存串语言。
- **自动提取**：`mlang/extract` 扫描源码生成翻译文件，已有翻译保留，新文本写空值占位。
- **配置错误一次报全**：所有配置错误用 `errors.Join` 一次返回。

## 快速开始

`config.yaml`：

```yaml
lang:
  default_language: zh-CN        # 协商不出语言时用
  languages: [en, zh-CN]         # 支持的语言
```

翻译文件 `translations/zh-CN.toml`：

```toml
["Hello, {{.Name}}!"]
other = "你好，{{.Name}}！"

["{{.Count}} items"]
one = "{{.Count}} item"
other = "{{.Count}} 件商品"
```

创建 `Translator` 并加载翻译：

```go
import (
	"embed"
	"io/fs"

	"github.com/qq1060656096/drugox/mconfig"
	"github.com/qq1060656096/drugox/mlang"
)

//go:embed translations
var translations embed.FS

func newTranslator(src *mconfig.Source) (*mlang.Translator, error) {
	var cfg mlang.Config
	if err := src.Decode("lang", &cfg); err != nil {
		return nil, err
	}
	tr, err := mlang.New(cfg) // New 会先校验配置
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(translations, "translations") // Load 读根目录，先定位到翻译目录
	if err != nil {
		return nil, err
	}
	if err := tr.Load(sub); err != nil {
		return nil, err
	}
	return tr, nil
}
```

使用：

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fmt.Fprintln(w, mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": "Gopher"}))
	fmt.Fprintln(w, mlang.FormatPlural(ctx, 3, "{{.Count}} item", "{{.Count}} items"))
})
http.ListenAndServe(":8080", tr.Middleware(mux)) // Middleware 协商语言，放进 ctx
```

```text
$ curl localhost:8080/hello
你好，Gopher！
3 件商品
$ curl 'localhost:8080/hello?lang=en'
Hello, Gopher!
3 items
```

`Translator` 可以被多个 goroutine 同时使用，`Load` 和翻译也可以并发。

## 配置

```go
type Config struct {
	SourceLanguage  string   `mapstructure:"source_language"`
	DefaultLanguage string   `mapstructure:"default_language"`
	Languages       []string `mapstructure:"languages"`
	Negotiation     []string `mapstructure:"negotiation"`
	QueryParam      string   `mapstructure:"query_param"`
	Cookie          string   `mapstructure:"cookie"`
	Header          string   `mapstructure:"header"`
}
```

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `source_language` | `en` | 代码里原文的语言 |
| `default_language` | 等于 `source_language` | 协商不出语言时用，必须在 `languages` 里 |
| `languages` | 只有 `default_language` | 支持的语言，协商结果只会是其中之一 |
| `negotiation` | `[query, cookie, header, accept_language]` | 按顺序尝试的协商方式，见[语言协商](#语言协商) |
| `query_param` | `lang` | `query` 方式的查询参数名 |
| `cookie` | `lang` | `cookie` 方式的 cookie 名 |
| `header` | `X-Language` | `header` 方式的请求头名 |

- 语言都用 BCP 47 标签，如 `en`、`zh-CN`、`zh-Hant-TW`。比较时按解析后的标签，`zh_cn`、`zh-cn` 和 `zh-CN` 是同一种语言，对外一律返回规范写法 `zh-CN`。
- `source_language` 不必在 `languages` 里；不在时协商不会选中它，但它的翻译文件照样加载，见[源语言的翻译文件](#源语言的翻译文件)。

完整的配置：

```yaml
lang:
  source_language: en
  default_language: zh-CN
  languages: [en, zh-CN, zh-TW, ja]
  negotiation: [query, cookie, header, accept_language]
  query_param: lang
  cookie: lang
  header: X-Language
```

`Config.Validate` 先填默认值再校验：语言标签都能解析、`default_language` 在 `languages` 里、协商方式名合法。所有错误一次返回：

```text
mlang: languages[2] "zh CN": language: tag is not well-formed
mlang: default_language "fr" is not in languages
mlang: negotiation[1]: unknown method "session"
```

`New` 会先调用 `Validate`；`Config` 实现了 `mconfig.Validator`，也可以和其他组件的配置一起用 `mconfig.Validate` 校验。语言没有内置的复数规则时 `New` 报错，如 `mlang: language "tlh": no plural rule registered for tlh`。

## 翻译

### 原文用英文写

代码里的原文统一用英文（源语言），写成字符串字面量，`mlang/extract` 才能提取：

```go
http.Error(w, mlang.T(ctx, "Article not found"), http.StatusNotFound)
mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": user.Name})
```

- 原文就是消息 ID：改了原文就是另一条消息，原来的翻译不再生效，需要重新翻译。
- 不要拼接原文：`mlang.T(ctx, "Hello, "+name)` 提取不到，每个名字也会变成一条不同的消息；变化的部分写成模板占位符。
- 业务代码统一用包级函数 `T`、`TC`、`FormatPlural`。`Translator` 上也有同名方法，区别只是用这个 `Translator` 翻译，语言同样从 ctx 取。

### 模板数据

占位符用 Go 模板语法（`text/template`），数据用 `map[string]any` 传入，传多个时只用第一个。

- 输出不做 HTML 转义（Drupal 的 `@name` 会转义）：`T(ctx, "Hi {{.Name}}", map[string]any{"Name": "<script>"})` 得到 `Hi <script>`。写进 HTML 时交给 `html/template` 转义。
- 翻译出错不返回错误：翻译的模板渲染失败（如写错了语法）时改用原文渲染，原文也渲染失败时原样返回原文。

### 带语境

同一个原文在不同地方意思不同时用 `TC` 加语境：

```go
mlang.TC(ctx, "verb", "Open")      // 打开
mlang.TC(ctx, "adjective", "Open") // 开放的
```

消息 ID 是 语境 + `ContextSeparator`（`"\x04"`）+ 原文，这是 gettext 的惯例。`"\x04"` 是不可见的控制字符，翻译文件里写在双引号字符串中，转义成 `\u0004`：

```toml
["verb\u0004Open"]
other = "打开"

["adjective\u0004Open"]
other = "开放的"
```

### 复数

```go
mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")
```

- `one` 是单数原文，`other` 是复数原文，消息 ID 是 `other`。
- 模板数据里自动加上 `Count`（值为 `n`），覆盖 data 里的同名项，不修改调用方的 map。
- 用哪种形式由当前语言的 CLDR 复数规则决定：英文 1 用 `one`，0 和其他数用 `other`；中文只有 `other`；俄文有 `one`、`few`、`many`、`other`。翻译文件里按目标语言写需要的形式。
- 翻译里缺少需要的形式时用 `other` 的翻译：en.toml 里只写了 `other = "{{.Count}} documents"`，n 为 1 时也得到 `1 documents`。所以给复数写翻译时，`one` 和 `other` 都要写。

### 查找顺序

1. 当前语言的翻译。当前语言是 ctx 里的语言，没有时用 `default_language`。
2. 源语言翻译文件（如 en.toml）里同 ID 的消息。
3. 原文。

翻译值为空字符串视为没有翻译。

- ctx 里的语言用 `WithLanguage` 放进去时不校验，不必和支持的语言完全一样：`zh`、`zh-Hans` 会匹配到 `zh-CN`；完全不匹配的（如 `fr`）按源语言输出。
- ctx 里没有 `Translator` 时用内置的兜底翻译器：没有加载任何翻译，总是按原文渲染模板，复数按英文规则。

## 翻译文件

每种语言一个 TOML 文件，文件名就是语言标签，如 `zh-CN.toml`。表名是消息 ID，加双引号，原文里的 `.`、空格、`{{` 都可以原样写；字段是 CLDR 复数形式 `zero`、`one`、`two`、`few`、`many`、`other`，普通文本只写 `other`：

```toml
["Hello, {{.Name}}!"]
other = "你好，{{.Name}}！"

["verb\u0004Open"]
other = "打开"

["{{.Count}} items"]
one = "{{.Count}} item"
other = "{{.Count}} 件商品"

["Delete"]
description = "删除按钮"          # 给翻译人员的说明，不影响翻译
other = ""                       # 空值：还没翻译，输出原文
```

除了复数形式，表里只能有 go-i18n 认识的字段（如 `description`）；写了别的字段（如 `note`）`Load` 报错。

### 加载

```go
// 一般按"框架 → 模块 → 项目"的顺序，项目的翻译最后加载，可以改写前面的措辞
for _, fsys := range []fs.FS{frameworkFS, articleFS, userFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

- `Load` 只读 `fs.FS` 根目录下的 `<语言>.toml`，语言必须在 `languages` 里或等于 `source_language`；其他文件和子目录忽略。嵌入的目录用 `fs.Sub` 定位到翻译目录，本地目录用 `os.DirFS`。
- 可以多次调用，后加载的同 ID 消息覆盖先加载的。空值不覆盖：`mlang/extract` 在项目里生成的空值占位，不会清掉框架里已有的翻译。
- 一次调用里任何一个文件出错（TOML 语法错误等）就返回错误，这次调用的文件都不加载：

```text
mlang: load zh-CN.toml: toml: expected ']' to close table name
mlang: load zh-CN.toml: reserved keys [other] mixed with unreserved keys [note]
```

建议的目录：

```text
translations/zh-CN.toml                           项目级
internal/module/article/translations/zh-CN.toml   article 模块
internal/module/user/translations/zh-CN.toml      user 模块
```

每个模块用 `//go:embed translations` 嵌入自己的翻译，装配时依次 `Load`。

### 源语言的翻译文件

源语言的文件（如 en.toml）不需要生成，只在想改原文的措辞、又不想改代码时手写：

```toml
["Log in"]
other = "Sign in"
```

改了以后英文界面显示 `Sign in`；其他语言缺少这条翻译时，也先用 `Sign in`，再用原文。

## 语言协商

当前语言按 `negotiation` 的顺序确定，第一个命中的生效，都没命中用 `default_language`：

| 方式 | 从哪里取 | 例子 |
| --- | --- | --- |
| `query` | 查询参数，参数名是 `query_param` | `?lang=zh-CN` |
| `cookie` | cookie，名字是 `cookie` | `lang=zh-CN` |
| `header` | 请求头，名字是 `header` | `X-Language: zh-CN` |
| `accept_language` | `Accept-Language` 头 | `Accept-Language: zh-Hans-CN;q=0.9,en;q=0.8` |

- `query`、`cookie`、`header` 的值必须是 `languages` 里的语言才算命中（`zh_cn` 也算 `zh-CN`）；不支持的语言、不合法的值不算命中，接着试下一种方式。
- `accept_language` 用 `golang.org/x/text/language` 的 `Matcher` 在 `languages` 里找最接近的语言，如 `zh-Hans-CN` 命中 `zh-CN`；一个都不匹配时不算命中。
- 协商结果都是 `Languages()` 里的值。
- 本包不写 cookie：用户切换语言时由应用设置 cookie。

### 中间件

`Translator.Middleware` 做三件事：

1. 用 `Negotiate` 协商语言，把语言和 `Translator` 放进 ctx，包级 `T`、`TC`、`FormatPlural` 直接可用；
2. 设置响应头 `Content-Language`；
3. 在响应头 `Vary` 里列出协商用到的请求头：`cookie` 列 `Cookie`，`header` 列配置的请求头，`accept_language` 列 `Accept-Language`；`query` 在 URL 里，本来就是缓存 key 的一部分，不用列。`Vary` 里已有的不重复加，`Vary` 为 `*` 时不加。

```text
Content-Language: zh-CN
Vary: Cookie
Vary: X-Language
Vary: Accept-Language
```

### 不在请求链路里

后台任务、消息消费者等没有请求的地方，自己把 `Translator` 和语言放进 ctx：

```go
ctx = mlang.WithTranslator(ctx, tr)
ctx = mlang.WithLanguage(ctx, user.Language) // 如用户资料里保存的语言
subject := mlang.T(ctx, "Your order has shipped")
```

只想知道请求的语言、不需要中间件时，用 `tr.Negotiate(r)`。`LanguageFromContext`、`FromContext` 取出 ctx 里的语言和 `Translator`。

## 提取翻译文本

```go
import "github.com/qq1060656096/drugox/mlang/extract"
```

`mlang/extract` 从 Go 源码里提取 `T`、`TC`、`FormatPlural` 调用的原文，合并写进各模块的翻译文件：已有的翻译保留，新文本写空值占位，翻译人员填上即可。对应 Drupal 的 potx 模块。

本包只是库，命令行由项目自己写，比如 `cmd/extract/main.go`：

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/qq1060656096/drugox/mlang/extract"
)

// 要生成翻译文件的语言，不含源语言 en
var languages = []string{"zh-CN", "ja"}

func main() {
	msgs, warnings, err := extract.Scan(".")
	if err != nil {
		log.Fatal(err)
	}
	for _, w := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", w)
	}
	for module, ms := range extract.GroupByDir(msgs, "internal/module") {
		dir := "translations" // 项目级
		if module != "" {
			dir = filepath.Join("internal/module", module, "translations")
		}
		for _, lang := range languages {
			path := filepath.Join(dir, lang+".toml")
			res, err := extract.WriteFile(path, ms, extract.WriteOptions{})
			if err != nil {
				log.Fatal(err)
			}
			fmt.Printf("%s: added %d, kept %d, obsolete %d\n", path, res.Added, res.Kept, res.Obsolete)
		}
	}
}
```

```bash
go run ./cmd/extract
```

### 扫描

`Scan(root)` 递归扫描 `root` 下的 `.go` 文件，按方法名和参数位置识别调用，不做类型检查：只要是选择器调用（包级函数 `mlang.T` 或方法 `tr.T`），方法名是 `T`、`TC` 或 `FormatPlural`，参数个数够，对应位置的参数就当作原文：

```go
mlang.T(ctx, "Article not found")                                 // ID: Article not found
tr.T(ctx, "Hello, {{.Name}}!", data)                              // ID: Hello, {{.Name}}!
mlang.TC(ctx, "verb", "Open")                                     // ID: verb\x04Open
mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items") // ID: {{.Count}} items
mlang.T(ctx, "Version 2.0 is out. " + "Update now.")              // 字面量拼接
mlang.T(ctx, `Say "hi"`)                                          // 反引号字符串
```

- 这些位置的参数必须是字符串字面量：双引号或反引号，可以加括号、用 `+` 拼接。
- 不加包名的调用（如 mlang 包内部的 `T(...)`）不识别；参数个数不够的调用（如 testify 的 `suite.T()`）不当作翻译调用，直接跳过。
- 同一个 ID 出现在多处时合并成一条消息，`Positions` 记录所有位置；同一原文既用于 `T` 又用于 `FormatPlural` 时按复数处理。
- 跳过 `vendor`、`testdata` 和以 `.` 或 `_` 开头的目录，也跳过 `_test.go` 和以 `.` 或 `_` 开头的文件：测试代码里的文本不会出现在界面上。
- 文件有语法错误时返回错误，如 `extract: broken.go:2:6: expected 'IDENT', found '{'`。

### 警告

提取不到的调用返回一条 `Warning`，打印出来是 `文件:行:列: 说明`：

```go
mlang.T(ctx, msg)              // text is not a string literal：原文是变量、常量或函数调用
mlang.T(ctx, "Hello, " + name) // 拼接里有非字面量，同上
mlang.TC(ctx, verbCtx, "Open") // msgctx is not a string literal
mlang.T(ctx, "")               // text is empty：空原文没有意义
```

```text
internal/module/article/handler.go:15:16: mlang.T: text is not a string literal
```

警告不一定是错误：运行时才知道内容的文本（如 `http.StatusText` 的结果）本来就提取不到，需要手工写进翻译文件；也可能是别的库里同名的方法被误认。

### 按模块分组

`GroupByDir(msgs, moduleRoot)` 按文件路径分组：在 `<moduleRoot>/<模块名>/` 下的文本归到该模块，其他（包括直接放在 `moduleRoot` 下的文件）归到 `""`，即项目级。

- 一条消息在多个模块里都用到时，每个模块各有一份，`Positions` 只含属于该模块的位置。
- 只返回有文本的分组：某个模块的文本全删光了，它就不在结果里，上面的命令不会再写它的翻译文件，文件里的条目也不会算作 `Obsolete`。

### 写翻译文件

`WriteFile(path, msgs, opts)` 把消息合并进翻译文件，文件和目录不存在时创建：

- 已有的条目原样保留，包括 `one`、`other` 以外的字段（如 `description`、`few`、`many`）；
- 新文本写空值占位：普通文本写 `other`，复数写 `one` 和 `other`；
- 代码里已经不用的条目默认保留，计入 `Obsolete`；`WriteOptions.Prune` 为 true 时删除，计入 `Pruned`；
- 输出按 ID 排序，表名一律加双引号，`"\x04"` 写成 `\u0004`，每次结果相同，便于 code review；
- 文件整个重写，原有的注释不保留；先写临时文件再 rename，中途出错不会留下半个文件；内容没变时不写。

例如原来的 `zh-CN.toml`：

```toml
# 注释
["Article not found"]
other = "找不到文章"
description = "404 页面"

["Old text"]
other = "旧文本"
```

代码里用到 `Article not found`、`TC(ctx, "verb", "Open")` 和 `FormatPlural(ctx, n, "{{.Count}} comment", "{{.Count}} comments")`，合并后（`Added: 2, Kept: 1, Obsolete: 1`）：

```toml
["Article not found"]
description = "404 页面"
other = "找不到文章"

["Old text"]
other = "旧文本"

["verb\u0004Open"]
other = ""

["{{.Count}} comments"]
one = ""
other = ""
```

翻译文件格式不对时返回错误，如 `extract: parse zh-CN.toml: message "Save" is not a table`。

## 和 Drupal 的对应关系

| Drupal | mlang |
| --- | --- |
| `t('Hello @name', ['@name' => $n])` | `T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": n})` |
| `t('Open', [], ['context' => 'verb'])` | `TC(ctx, "verb", "Open")` |
| `formatPlural($n, '1 item', '@count items')` | `FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")` |
| `t()` 的 `langcode` 选项 | `WithLanguage(ctx, "zh-CN")` |
| `TranslationManager::addTranslator()` | 多次调用 `Translator.Load`，后加载的覆盖先加载的 |
| 语言协商插件（URL、session、browser……） | 配置 `negotiation`：`query`、`cookie`、`header`、`accept_language` |
| potx 模块提取字符串，生成 .pot / .po | `extract.Scan` 提取，`extract.WriteFile` 写 `<语言>.toml` |
| locale 模块导入、合并已有翻译 | `extract.WriteFile` 保留已有翻译，只追加新文本 |

下面这些不做：

| 不做 | 原因和替代办法 |
| --- | --- |
| 内容（数据）多语言（content_translation） | 本包只翻译界面文本；数据的多语言由业务表自己设计 |
| 翻译存数据库、后台界面里改翻译 | 翻译放在代码仓库的 TOML 文件里，跟代码一起评审、发布 |
| .po / .pot 文件 | 用 TOML，go-i18n 原生支持 |
| 占位符自动转义（`@name`） | 用 `text/template`，不转义；写进 HTML 时交给 `html/template` |

## 出错时

翻译本身不会出错：`T`、`TC`、`FormatPlural` 不返回错误，找不到翻译或模板渲染失败时都有回落（见[查找顺序](#查找顺序)和[模板数据](#模板数据)）。

会返回错误的只有创建和加载，本包没有定义可以用 `errors.Is` 判断的错误变量：

| 来源 | 错误 |
| --- | --- |
| `Validate`、`New` | 配置错误，用 `errors.Join` 一次返回；语言没有复数规则 |
| `Load` | 读不了目录（`mlang: load: ...`）；某个文件不是合法的翻译文件（`mlang: load zh-CN.toml: ...`） |
| `extract.Scan` | 走不了目录、文件有语法错误 |
| `extract.WriteFile` | 读写文件失败、翻译文件格式不对 |

mlang 返回的错误都以 `mlang:` 开头，extract 返回的都以 `extract:` 开头。

## API 一览

mlang：

| 名称 | 说明 |
| --- | --- |
| `New(cfg) (*Translator, error)` | 校验配置并创建 `Translator`，创建后还没有翻译 |
| `(Config).Validate() error` | 填默认值后校验配置，所有错误一次返回 |
| `(*Translator).Load(fsys) error` | 加载 `fsys` 根目录下的 `<语言>.toml`，可以多次调用 |
| `(*Translator).Languages() []string` | 支持的语言，规范写法，顺序和配置一致 |
| `(*Translator).T`、`TC`、`FormatPlural` | 用这个 `Translator` 翻译，语言从 ctx 取 |
| `(*Translator).Negotiate(r) string` | 协商请求的语言 |
| `(*Translator).Middleware(next) http.Handler` | 协商语言，放进 ctx，设置 `Content-Language` 和 `Vary` |
| `T`、`TC`、`FormatPlural` | 包级函数，用 ctx 里的 `Translator` 翻译，没有时按原文输出 |
| `WithTranslator(ctx, t)`、`FromContext(ctx)` | 放进、取出 ctx 里的 `Translator` |
| `WithLanguage(ctx, lang)`、`LanguageFromContext(ctx)` | 放进、取出 ctx 里的当前语言 |
| `ContextSeparator` | `TC` 消息 ID 里语境和原文之间的分隔符 `"\x04"` |

mlang/extract：

| 名称 | 说明 |
| --- | --- |
| `Scan(root) ([]Message, []Warning, error)` | 扫描源码，提取原文，结果按 ID 排序 |
| `GroupByDir(msgs, moduleRoot) map[string][]Message` | 按模块目录分组，`""` 是项目级 |
| `WriteFile(path, msgs, opts) (WriteResult, error)` | 合并进翻译文件 |
| `Message` | 一条可翻译文本：`ID`、`Context`、`One`、`Other`、`Positions` |
| `Warning` | 提取不到的调用：`Pos`、`Msg` |
| `WriteOptions` | `Prune`：删除代码里已经不用的条目 |
| `WriteResult` | `Added`、`Kept`、`Obsolete`、`Pruned` |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mlang
```

```bash
go doc -all github.com/qq1060656096/drugox/mlang/extract
```

## 测试

```bash
go test ./mlang/...
```

`example_test.go` 里的 `Example`、`ExampleTranslator_Negotiate`、`ExampleTranslator_Middleware` 带 `// Output:`，会作为测试运行，输出和文档保持一致。

业务代码的单元测试一般不需要 `Translator`：ctx 里没有它时包级函数按原文输出，直接断言英文原文即可。

```go
got := article.NotFoundMessage(context.Background())
assert.Equal(t, "Article not found", got)
```

要检查翻译时，用 `fstest.MapFS` 准备翻译文件，再用 `WithTranslator`、`WithLanguage` 放进 ctx：

```go
tr, err := mlang.New(mlang.Config{Languages: []string{"en", "zh-CN"}})
require.NoError(t, err)
require.NoError(t, tr.Load(fstest.MapFS{
	"zh-CN.toml": {Data: []byte("[\"Article not found\"]\nother = \"找不到文章\"\n")},
}))
ctx := mlang.WithLanguage(mlang.WithTranslator(context.Background(), tr), "zh-CN")
assert.Equal(t, "找不到文章", article.NotFoundMessage(ctx))
```
