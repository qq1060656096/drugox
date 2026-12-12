# mlang

[简体中文](README.md) | English

The `mlang` package translates UI text the way Drupal's `t()` does: write the English source text directly in code, and the source text is the message ID, so untranslated text is output as is. It supports translation with message context and plurals, negotiates the requested language in a configured order, and loads translation files from multiple places, where later loads override earlier ones. It is built on [go-i18n](https://github.com/nicksnyder/go-i18n).

```go
import "github.com/qq1060656096/drugox/mlang"
```

Business code uses only three functions, all of which take the translator and current language from ctx:

| Function | Purpose | Drupal |
| --- | --- | --- |
| `T(ctx, text, data...)` | Translate a piece of text | `t()` |
| `TC(ctx, msgctx, text, data...)` | Translate with message context, to tell apart different meanings of the same source text | the `context` option of `t()` |
| `FormatPlural(ctx, n, one, other, data...)` | Pick singular or plural by count | `formatPlural()` |

The `mlang/extract` subpackage scans source code and merges the text to translate into translation files; see [Extract translation text](#extract-translation-text).

This package only translates UI text (buttons, hints, error messages, and so on). It does not do content (data) localization, and translations are not stored in a database.

## Features

- **Source text is the message ID**: no keys like `menu.save`; just write `mlang.T(ctx, "Save")`. When a translation is missing or empty, the source text is output, so no key or blank ever shows on the page.
- **Translator and language come from ctx**: middleware negotiates the language and puts it into ctx, and business code only passes ctx. When ctx has no translator (unit tests, background jobs), the source text is output and nothing panics.
- **Message context and plurals**: `TC` tells apart different meanings of the same source text; `FormatPlural` picks the form by CLDR plural rules, with the rules for every language built in.
- **Layered translation overrides**: the framework, modules and the project each ship their own translations; call `Load` multiple times and later loads override earlier ones. Empty values do not override.
- **Configurable language negotiation**: query, cookie, header and `Accept-Language` are tried in the configured order, and the result is always a supported language. `Content-Language` and `Vary` are set automatically so caches don't mix up languages.
- **Automatic extraction**: `mlang/extract` scans source code to generate translation files; existing translations are kept, and new text gets an empty placeholder.
- **All configuration errors reported at once**: all configuration errors are returned together with `errors.Join`.

## Quick start

`config.yaml`:

```yaml
lang:
  default_language: zh-CN        # used when negotiation finds no language
  languages: [en, zh-CN]         # supported languages
```

Translation file `translations/zh-CN.toml`:

```toml
["Hello, {{.Name}}!"]
other = "你好，{{.Name}}！"

["{{.Count}} items"]
one = "{{.Count}} item"
other = "{{.Count}} 件商品"
```

Create a `Translator` and load the translations:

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
	tr, err := mlang.New(cfg) // New validates the config first
	if err != nil {
		return nil, err
	}
	sub, err := fs.Sub(translations, "translations") // Load reads the root directory, so locate the translations directory first
	if err != nil {
		return nil, err
	}
	if err := tr.Load(sub); err != nil {
		return nil, err
	}
	return tr, nil
}
```

Usage:

```go
mux := http.NewServeMux()
mux.HandleFunc("GET /hello", func(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	fmt.Fprintln(w, mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": "Gopher"}))
	fmt.Fprintln(w, mlang.FormatPlural(ctx, 3, "{{.Count}} item", "{{.Count}} items"))
})
http.ListenAndServe(":8080", tr.Middleware(mux)) // Middleware negotiates the language and puts it into ctx
```

```text
$ curl localhost:8080/hello
你好，Gopher！
3 件商品
$ curl 'localhost:8080/hello?lang=en'
Hello, Gopher!
3 items
```

A `Translator` is safe for concurrent use by multiple goroutines, and `Load` and translation can also run concurrently.

## Configuration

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

| Field | Default value | Description |
| --- | --- | --- |
| `source_language` | `en` | The language of the source text in code |
| `default_language` | same as `source_language` | Used when negotiation finds no language; must be in `languages` |
| `languages` | only `default_language` | Supported languages; the negotiation result is always one of them |
| `negotiation` | `[query, cookie, header, accept_language]` | Negotiation methods tried in order; see [Language negotiation](#language-negotiation) |
| `query_param` | `lang` | Query parameter name for the `query` method |
| `cookie` | `lang` | Cookie name for the `cookie` method |
| `header` | `X-Language` | Request header name for the `header` method |

- Languages are BCP 47 tags, such as `en`, `zh-CN` and `zh-Hant-TW`. Comparison uses the parsed tag, so `zh_cn`, `zh-cn` and `zh-CN` are the same language, and the canonical form `zh-CN` is always returned.
- `source_language` does not have to be in `languages`. If it isn't, negotiation never selects it, but its translation file is still loaded; see [Source-language translation files](#source-language-translation-files).

Full configuration:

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

`Config.Validate` fills in default values and then validates: language tags must parse, `default_language` must be in `languages`, and negotiation method names must be valid. All errors are returned at once:

```text
mlang: languages[2] "zh CN": language: tag is not well-formed
mlang: default_language "fr" is not in languages
mlang: negotiation[1]: unknown method "session"
```

`New` calls `Validate` first. `Config` implements `mconfig.Validator`, so it can also be validated together with other components' configuration using `mconfig.Validate`. `New` returns an error when a language has no built-in plural rule, such as `mlang: language "tlh": no plural rule registered for tlh`.

## Translation

### Write source text in English

Write the source text in code in English (the source language) as string literals, so that `mlang/extract` can extract it:

```go
http.Error(w, mlang.T(ctx, "Article not found"), http.StatusNotFound)
mlang.T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": user.Name})
```

- The source text is the message ID: changing the source text creates a different message, and the old translation no longer applies, so it must be translated again.
- Don't concatenate source text: `mlang.T(ctx, "Hello, "+name)` can't be extracted, and every name becomes a different message. Write the varying part as a template placeholder.
- Business code uses the package-level functions `T`, `TC` and `FormatPlural`. `Translator` has methods of the same names; the only difference is that they translate with that `Translator`, and the language still comes from ctx.

### Template data

Placeholders use Go template syntax (`text/template`). Pass data as a `map[string]any`; if you pass several, only the first is used.

- Output is not HTML-escaped (Drupal's `@name` escapes): `T(ctx, "Hi {{.Name}}", map[string]any{"Name": "<script>"})` gives `Hi <script>`. When writing into HTML, leave the escaping to `html/template`.
- Translation does not return errors: if rendering the translated template fails (for example a syntax mistake), the source text is rendered instead; if that fails too, the source text is returned as is.

### With message context

When the same source text means different things in different places, add a message context with `TC`:

```go
mlang.TC(ctx, "verb", "Open")      // 打开
mlang.TC(ctx, "adjective", "Open") // 开放的
```

The message ID is the context + `ContextSeparator` (`"\x04"`) + the source text, which is the gettext convention. `"\x04"` is an invisible control character; in a translation file it is written in a double-quoted string, escaped as `\u0004`:

```toml
["verb\u0004Open"]
other = "打开"

["adjective\u0004Open"]
other = "开放的"
```

### Plurals

```go
mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")
```

- `one` is the singular source text and `other` is the plural source text; the message ID is `other`.
- `Count` (with the value `n`) is added to the template data automatically. It overrides a same-named entry in data, and the caller's map is not modified.
- Which form is used is decided by the current language's CLDR plural rules: in English, 1 uses `one` and 0 and other numbers use `other`; Chinese has only `other`; Russian has `one`, `few`, `many` and `other`. Write the forms the target language needs in the translation file.
- When a needed form is missing from a translation, the `other` translation is used: if en.toml has only `other = "{{.Count}} documents"`, n = 1 also gives `1 documents`. So when writing plural translations, write both `one` and `other`.

### Lookup order

1. The translation in the current language. The current language is the one in ctx, or `default_language` if there is none.
2. The message with the same ID in the source-language translation file (such as en.toml).
3. The source text.

A translation value that is an empty string counts as no translation.

- A language put into ctx with `WithLanguage` is not validated and need not match a supported language exactly: `zh` and `zh-Hans` match `zh-CN`; one that matches nothing (such as `fr`) is output in the source language.
- When ctx has no `Translator`, a built-in fallback translator is used: it has no translations loaded, always renders the template with the source text, and applies English plural rules.

## Translation files

There is one TOML file per language, and the file name is the language tag, such as `zh-CN.toml`. A table name is a message ID, in double quotes; `.`, spaces and `{{` in the source text can be written as is. The fields are the CLDR plural forms `zero`, `one`, `two`, `few`, `many` and `other`; plain text uses only `other`:

```toml
["Hello, {{.Name}}!"]
other = "你好，{{.Name}}！"

["verb\u0004Open"]
other = "打开"

["{{.Count}} items"]
one = "{{.Count}} item"
other = "{{.Count}} 件商品"

["Delete"]
description = "删除按钮"          # note for translators; does not affect the translation
other = ""                       # empty value: not translated yet, the source text is output
```

Besides the plural forms, a table may only contain fields go-i18n recognizes (such as `description`); `Load` returns an error if it finds other fields (such as `note`).

### Loading

```go
// Usually in the order "framework → modules → project"; the project's translations load last and can rewrite earlier wording
for _, fsys := range []fs.FS{frameworkFS, articleFS, userFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

- `Load` only reads `<language>.toml` in the root of the `fs.FS`; the language must be in `languages` or equal to `source_language`. Other files and subdirectories are ignored. For an embedded directory, use `fs.Sub` to locate the translations directory; for a local directory, use `os.DirFS`.
- It can be called multiple times, and later loads override earlier messages with the same ID. Empty values do not override: the empty placeholders that `mlang/extract` generates in the project don't wipe out translations the framework already has.
- If any file in one call has an error (such as a TOML syntax error), the call returns an error and none of its files are loaded:

```text
mlang: load zh-CN.toml: toml: expected ']' to close table name
mlang: load zh-CN.toml: reserved keys [other] mixed with unreserved keys [note]
```

Suggested layout:

```text
translations/zh-CN.toml                           project level
internal/module/article/translations/zh-CN.toml   article module
internal/module/user/translations/zh-CN.toml      user module
```

Each module embeds its own translations with `//go:embed translations`, and they are `Load`ed in turn during wiring.

### Source-language translation files

Source-language files (such as en.toml) don't need to be generated. Write them by hand only when you want to change the wording of the source text without changing code:

```toml
["Log in"]
other = "Sign in"
```

After that, the English UI shows `Sign in`. Other languages that lack a translation for this message also use `Sign in` first, then the source text.

## Language negotiation

The current language is determined in the order of `negotiation`: the first method that matches wins, and if none match, `default_language` is used:

| Method | Where it reads from | Example |
| --- | --- | --- |
| `query` | Query parameter, named by `query_param` | `?lang=zh-CN` |
| `cookie` | Cookie, named by `cookie` | `lang=zh-CN` |
| `header` | Request header, named by `header` | `X-Language: zh-CN` |
| `accept_language` | The `Accept-Language` header | `Accept-Language: zh-Hans-CN;q=0.9,en;q=0.8` |

- A value from `query`, `cookie` or `header` matches only if it is a language in `languages` (`zh_cn` counts as `zh-CN`). Unsupported languages and invalid values don't match, and the next method is tried.
- `accept_language` uses the `Matcher` from `golang.org/x/text/language` to find the closest language in `languages`; for example `zh-Hans-CN` matches `zh-CN`. If none match, it doesn't count as a match.
- Negotiation results are always values from `Languages()`.
- This package does not write cookies: the application sets the cookie when the user switches language.

### Middleware

`Translator.Middleware` does three things:

1. Negotiates the language with `Negotiate` and puts the language and the `Translator` into ctx, so the package-level `T`, `TC` and `FormatPlural` work directly;
2. Sets the `Content-Language` response header;
3. Lists the request headers used for negotiation in the `Vary` response header: `Cookie` for `cookie`, the configured header for `header`, and `Accept-Language` for `accept_language`. `query` is in the URL, which is already part of the cache key, so it isn't listed. Entries already in `Vary` are not added again, and nothing is added when `Vary` is `*`.

```text
Content-Language: zh-CN
Vary: Cookie
Vary: X-Language
Vary: Accept-Language
```

### Outside the request path

Where there is no request, such as background jobs and message consumers, put the `Translator` and language into ctx yourself:

```go
ctx = mlang.WithTranslator(ctx, tr)
ctx = mlang.WithLanguage(ctx, user.Language) // e.g. the language saved in the user's profile
subject := mlang.T(ctx, "Your order has shipped")
```

If you only want to know the request's language and don't need the middleware, use `tr.Negotiate(r)`. `LanguageFromContext` and `FromContext` return the language and the `Translator` from ctx.

## Extract translation text

```go
import "github.com/qq1060656096/drugox/mlang/extract"
```

`mlang/extract` extracts the source text of `T`, `TC` and `FormatPlural` calls from Go source code and merges it into each module's translation file: existing translations are kept, and new text gets an empty placeholder for translators to fill in. It corresponds to Drupal's potx module.

This package is only a library; the project writes its own command line, for example `cmd/extract/main.go`:

```go
package main

import (
	"fmt"
	"log"
	"os"
	"path/filepath"

	"github.com/qq1060656096/drugox/mlang/extract"
)

// Languages to generate translation files for, excluding the source language en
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
		dir := "translations" // project level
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

### Scan

`Scan(root)` recursively scans the `.go` files under `root`. It recognizes calls by method name and argument position, without type checking: any selector call (the package-level function `mlang.T` or a method such as `tr.T`) whose method name is `T`, `TC` or `FormatPlural` and that has enough arguments treats the argument at the corresponding position as the source text:

```go
mlang.T(ctx, "Article not found")                                 // ID: Article not found
tr.T(ctx, "Hello, {{.Name}}!", data)                              // ID: Hello, {{.Name}}!
mlang.TC(ctx, "verb", "Open")                                     // ID: verb\x04Open
mlang.FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items") // ID: {{.Count}} items
mlang.T(ctx, "Version 2.0 is out. " + "Update now.")              // literal concatenation
mlang.T(ctx, `Say "hi"`)                                          // backtick string
```

- Arguments at these positions must be string literals: double-quoted or backtick strings, optionally parenthesized or joined with `+`.
- Calls without a package name (such as `T(...)` inside the mlang package) are not recognized; calls with too few arguments (such as testify's `suite.T()`) are not treated as translation calls and are skipped.
- When the same ID appears in several places, it is merged into one message, and `Positions` records all the locations. If the same source text is used for both `T` and `FormatPlural`, it is treated as plural.
- `vendor`, `testdata` and directories starting with `.` or `_` are skipped, as are `_test.go` files and files starting with `.` or `_`: text in test code never appears in the UI.
- A file with a syntax error produces an error, such as `extract: broken.go:2:6: expected 'IDENT', found '{'`.

### Warnings

A call that can't be extracted yields a `Warning`, printed as `file:line:column: description`:

```go
mlang.T(ctx, msg)              // text is not a string literal: the source text is a variable, constant or function call
mlang.T(ctx, "Hello, " + name) // the concatenation contains a non-literal, same as above
mlang.TC(ctx, verbCtx, "Open") // msgctx is not a string literal
mlang.T(ctx, "")               // text is empty: empty source text is meaningless
```

```text
internal/module/article/handler.go:15:16: mlang.T: text is not a string literal
```

A warning is not necessarily an error: text whose content is only known at runtime (such as the result of `http.StatusText`) can't be extracted by nature and must be written into the translation file by hand; it may also be a same-named method from another library that was mistaken for a translation call.

### Group by module

`GroupByDir(msgs, moduleRoot)` groups by file path: text under `<moduleRoot>/<module name>/` goes to that module, and everything else (including files placed directly under `moduleRoot`) goes to `""`, the project level.

- A message used in several modules gets one copy per module, and `Positions` contains only the locations belonging to that module.
- Only groups that have text are returned: if all of a module's text is deleted, it no longer appears in the result, the command above no longer writes its translation file, and the entries in that file are not counted as `Obsolete`.

### Write translation files

`WriteFile(path, msgs, opts)` merges messages into a translation file, creating the file and directory if they don't exist:

- Existing entries are kept as they are, including fields other than `one` and `other` (such as `description`, `few`, `many`);
- New text gets an empty placeholder: plain text gets `other`, plurals get `one` and `other`;
- Entries no longer used in code are kept by default and counted in `Obsolete`; when `WriteOptions.Prune` is true they are deleted and counted in `Pruned`;
- Output is sorted by ID, table names are always double-quoted, and `"\x04"` is written as `\u0004`, so the result is the same every time, which helps code review;
- The file is rewritten entirely and existing comments are not kept; it writes a temporary file and then renames it, so an error midway leaves no half-written file; nothing is written when the content is unchanged.

For example, the original `zh-CN.toml`:

```toml
# comment
["Article not found"]
other = "找不到文章"
description = "404 页面"

["Old text"]
other = "旧文本"
```

The code uses `Article not found`, `TC(ctx, "verb", "Open")` and `FormatPlural(ctx, n, "{{.Count}} comment", "{{.Count}} comments")`; after merging (`Added: 2, Kept: 1, Obsolete: 1`):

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

A malformed translation file returns an error, such as `extract: parse zh-CN.toml: message "Save" is not a table`.

## Relationship to Drupal

| Drupal | mlang |
| --- | --- |
| `t('Hello @name', ['@name' => $n])` | `T(ctx, "Hello, {{.Name}}!", map[string]any{"Name": n})` |
| `t('Open', [], ['context' => 'verb'])` | `TC(ctx, "verb", "Open")` |
| `formatPlural($n, '1 item', '@count items')` | `FormatPlural(ctx, n, "{{.Count}} item", "{{.Count}} items")` |
| the `langcode` option of `t()` | `WithLanguage(ctx, "zh-CN")` |
| `TranslationManager::addTranslator()` | Call `Translator.Load` multiple times; later loads override earlier ones |
| Language negotiation plugins (URL, session, browser, ...) | The `negotiation` setting: `query`, `cookie`, `header`, `accept_language` |
| The potx module extracts strings and generates .pot / .po | `extract.Scan` extracts, `extract.WriteFile` writes `<language>.toml` |
| The locale module imports and merges existing translations | `extract.WriteFile` keeps existing translations and only appends new text |

What is not done:

| Not done | Reason and alternative |
| --- | --- |
| Content (data) localization (content_translation) | This package only translates UI text; localization of data is designed by the business tables themselves |
| Storing translations in a database, editing translations in an admin UI | Translations live in TOML files in the code repository, reviewed and released together with the code |
| .po / .pot files | Use TOML, which go-i18n supports natively |
| Automatic placeholder escaping (`@name`) | Uses `text/template`, which does not escape; when writing into HTML, leave it to `html/template` |

## When things go wrong

Translation itself never fails: `T`, `TC` and `FormatPlural` don't return errors, and when a translation isn't found or template rendering fails there is always a fallback (see [Lookup order](#lookup-order) and [Template data](#template-data)).

Only creation and loading return errors, and this package defines no error variables to test with `errors.Is`:

| Source | Error |
| --- | --- |
| `Validate`, `New` | Configuration errors, returned together with `errors.Join`; a language with no plural rule |
| `Load` | The directory can't be read (`mlang: load: ...`); a file is not a valid translation file (`mlang: load zh-CN.toml: ...`) |
| `extract.Scan` | A directory can't be walked, or a file has a syntax error |
| `extract.WriteFile` | Reading or writing the file fails, or the translation file is malformed |

Errors returned by mlang all start with `mlang:`, and those returned by extract all start with `extract:`.

## API overview

mlang:

| Name | Description |
| --- | --- |
| `New(cfg) (*Translator, error)` | Validates the config and creates a `Translator`, which has no translations yet |
| `(Config).Validate() error` | Fills in default values and validates the config, returning all errors at once |
| `(*Translator).Load(fsys) error` | Loads `<language>.toml` in the root of `fsys`; can be called multiple times |
| `(*Translator).Languages() []string` | Supported languages in canonical form, in the configured order |
| `(*Translator).T`, `TC`, `FormatPlural` | Translate with this `Translator`; the language comes from ctx |
| `(*Translator).Negotiate(r) string` | Negotiates the request's language |
| `(*Translator).Middleware(next) http.Handler` | Negotiates the language, puts it into ctx, and sets `Content-Language` and `Vary` |
| `T`, `TC`, `FormatPlural` | Package-level functions that translate with the `Translator` in ctx, or output the source text if there is none |
| `WithTranslator(ctx, t)`, `FromContext(ctx)` | Put the `Translator` into ctx, and get it back |
| `WithLanguage(ctx, lang)`, `LanguageFromContext(ctx)` | Put the current language into ctx, and get it back |
| `ContextSeparator` | The separator `"\x04"` between the context and the source text in a `TC` message ID |

mlang/extract:

| Name | Description |
| --- | --- |
| `Scan(root) ([]Message, []Warning, error)` | Scans source code and extracts source text; results are sorted by ID |
| `GroupByDir(msgs, moduleRoot) map[string][]Message` | Groups by module directory; `""` is the project level |
| `WriteFile(path, msgs, opts) (WriteResult, error)` | Merges into a translation file |
| `Message` | A piece of translatable text: `ID`, `Context`, `One`, `Other`, `Positions` |
| `Warning` | A call that can't be extracted: `Pos`, `Msg` |
| `WriteOptions` | `Prune`: delete entries no longer used in code |
| `WriteResult` | `Added`, `Kept`, `Obsolete`, `Pruned` |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mlang
```

```bash
go doc -all github.com/qq1060656096/drugox/mlang/extract
```

## Tests

```bash
go test ./mlang/...
```

`Example`, `ExampleTranslator_Negotiate` and `ExampleTranslator_Middleware` in `example_test.go` have `// Output:` comments and run as tests, so the output stays consistent with the documentation.

Unit tests of business code generally don't need a `Translator`: without one in ctx, the package-level functions output the source text, so you can assert the English source text directly.

```go
got := article.NotFoundMessage(context.Background())
assert.Equal(t, "Article not found", got)
```

To check translations, prepare translation files with `fstest.MapFS`, then put them into ctx with `WithTranslator` and `WithLanguage`:

```go
tr, err := mlang.New(mlang.Config{Languages: []string{"en", "zh-CN"}})
require.NoError(t, err)
require.NoError(t, tr.Load(fstest.MapFS{
	"zh-CN.toml": {Data: []byte("[\"Article not found\"]\nother = \"找不到文章\"\n")},
}))
ctx := mlang.WithLanguage(mlang.WithTranslator(context.Background(), tr), "zh-CN")
assert.Equal(t, "找不到文章", article.NotFoundMessage(ctx))
```
