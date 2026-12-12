# mvalid

[简体中文](README.md) | English

The `mvalid` package validates data by a struct's `validate` tags (using [validator](https://github.com/go-playground/validator)), translates the messages with `mlang.T`, and ships Chinese translations. It does not depend on HTTP: HTTP handlers, the command line, queue consumers, and long-running jobs can all use it to validate input. Failed validation returns `*mvalid.Error`, and each entry point decides how to output it; for example, `WriteError` in [mhttpx](../mhttpx/README.en.md) writes it as a 422 with a list of field errors.

```go
import "github.com/qq1060656096/drugox/mvalid"
```

These are the names business code uses most:

| Name | Purpose | Drupal |
| --- | --- | --- |
| `Validate(ctx, v)` | Validate a struct by its `validate` tags | `$entity->validate()` |
| `*Error`, `FieldError` | Failed validation; `Fields` lists each failing field | `ConstraintViolationList` |
| `Validator()` | The shared validator, for registering custom rules | Constraint plugins |

Projects started with the `app` package do not load the translations themselves: `app` loads mvalid's built-in translations after mhttpx and before the modules. `mhttpx.Bind` and `mhttpx.Decode` also use it to validate after decoding the request body.

## Features

- **Independent of how it is called**: it depends only on ctx and the struct, so validation lives in the module's application layer (service), and input from every entry point (HTTP, command line, queue, and so on) goes through the same rules.
- **Field names match the API**: field names use the json tag names, with nested fields such as `author.name` and `items[0].sku`.
- **Multilingual messages**: common rules have dedicated messages, translated into the language in ctx, with Chinese translations built in.
- **One kind of error**: failed validation is always `*Error`; an entry point checks it with `errors.As` and outputs it its own way.

## Quick start

```go
type CreateArticleInput struct {
	Title  string `json:"title" validate:"required,max=200"`
	Status string `json:"status" validate:"omitempty,oneof=draft published"`
}

func (s *ArticleService) Create(ctx context.Context, in CreateArticleInput) (Output, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err // *mvalid.Error
	}
	// ...call the business logic
}
```

Each entry point outputs the error its own way. An HTTP handler just returns it, and `mhttpx.WriteError` writes a 422:

```json
{"type":"about:blank","title":"Unprocessable Entity","status":422,"instance":"/articles","errors":[{"field":"title","rule":"required","message":"title is required"},{"field":"status","rule":"oneof","message":"status must be one of: draft, published"}]}
```

A command can print the messages one by one:

```go
var ve *mvalid.Error
if errors.As(err, &ve) {
	for _, f := range ve.Fields {
		fmt.Fprintln(os.Stderr, f.Message)
	}
}
```

## Validation rules

Struct fields declare rules with the `validate` tag; for the syntax see the [validator docs](https://pkg.go.dev/github.com/go-playground/validator/v10):

```go
type CreateArticleInput struct {
	Title  string   `json:"title" validate:"required,max=200"`
	Email  string   `json:"email" validate:"omitempty,email"`
	Status string   `json:"status" validate:"oneof=draft published"`
	Tags   []string `json:"tags" validate:"max=5,dive,min=1"`
	Author Author   `json:"author"`
}
```

- Field names use the json tag names, with nested fields such as `author.name` and `items[0].sku`; when the json tag is `-` or has no name, the Go field name is used.
- `WithRequiredStructEnabled` is on: struct-typed fields can also use `required`.
- `v` can be a struct or a pointer to one; failed validation returns `*Error`, whose `Fields` lists each failing field in field order.
- If `v` is not a struct (or a pointer to one), it returns `*validator.InvalidValidationError`, which is a caller error.

Data that does not come from JSON (query parameters, command-line arguments, and so on) works the same way: fill it into a struct first and then validate; field names still use the json tag names:

```go
type ListQuery struct {
	Page int `json:"page" validate:"omitempty,min=1"`
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

if err := mvalid.Validate(ctx, ListQuery{Page: page, Size: size}); err != nil {
	return err
}
```

## Custom rules

`Validator()` returns the shared `*validator.Validate` used by `Validate` (`mhttpx.Bind` uses it too); register rules at startup:

```go
err := mvalid.Validator().RegisterValidation("slug", func(fl validator.FieldLevel) bool {
	return slugRE.MatchString(fl.Field().String())
})
```

The message for a custom rule is `{{.Field}} is invalid`, such as `slug is invalid`.

## Messages

These rules have dedicated messages; other rules (including custom ones) use `{{.Field}} is invalid`:

| Rule | Message (English source text) |
| --- | --- |
| `required` | `{{.Field}} is required` |
| `email`, `url`, `uuid` | `{{.Field}} must be a valid email address`, `... a valid URL`, `... a valid UUID` |
| `min`, `gte` | `{{.Field}} must be at least {{.Param}}` |
| `max`, `lte` | `{{.Field}} must be at most {{.Param}}` |
| `len` | `{{.Field}} must be equal to {{.Param}}` |
| `gt`, `lt` | `{{.Field}} must be greater than {{.Param}}`, `... less than {{.Param}}` |
| `oneof` | `{{.Field}} must be one of: {{.Param}}`, with options joined by `, ` |
| `numeric` | `{{.Field}} must be a number` |
| `alphanum` | `{{.Field}} must contain only letters and numbers` |
| `datetime` | `{{.Field}} must be a date/time in the format {{.Param}}` |

`min`, `max`, `len`, `gte`, `lte`, `gt`, and `lt` use different messages by field type: the table above is for numbers; strings compare length, such as `{{.Field}} length must be at least {{.Param}}`; slices, arrays, and maps compare element count, such as `{{.Field}} item count must be at most {{.Param}}`.

In the template data, `Field` is the field name (such as `author.name`) and `Param` is the rule parameter (such as `200` in `max=200`).

## Translations

Messages are translated with `mlang.T`. The language comes from ctx, and when ctx has no `Translator`, the English source text is output:

- HTTP requests must pass through `Translator.Middleware` first;
- for module commands run by `app`, `cmd.Context()` already carries `a.Lang`, which translates into `lang.default_language`;
- other entry points (queue consumers, long-running jobs) put it into ctx with `mlang.WithTranslator(ctx, tr)`.

mvalid ships Chinese translations (`zh-CN.toml`), available through `TranslationsFS()`. Load it before the modules, in the order "framework → module → project"; module and project translation files can override the same source text:

```go
for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS(), articleFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

For example, to phrase something differently in a project, write the same source text in the project's `translations/zh-CN.toml`:

```toml
["{{.Field}} is required"]
other = "请填写 {{.Field}}"
```

Other languages are translated by the project itself; see `translations/zh-CN.toml` for the source text.

## Mapping to Drupal

| Drupal | mvalid |
| --- | --- |
| Field constraints, `$entity->validate()` | `validate` tags, `Validate` |
| `ConstraintViolationList` | `Fields` of `*Error` |
| The property path and message of a `ConstraintViolation` | `Field` and `Message` of `FieldError` |
| Constraint plugins | `Validator().RegisterValidation` |

Drupal attaches constraints to entity fields and validates before saving the entity; here the rules live on the input structs shared by the entry points, and the application layer validates them before calling the business logic.

## Error handling

| Error | When |
| --- | --- |
| `*Error` | Validation failed; `Fields` holds each field's `Field`, `Rule`, and `Message` |
| `*validator.InvalidValidationError` | `v` is not a struct, a caller error |

Check `*Error` with `errors.As`; wrapped errors work too. The error text starts with `mvalid:` and lists the fields and rules, such as `mvalid: validation failed: title (required), tags[0] (min)`; the human-readable messages are in the `Message` of `Fields`.

## API overview

| Name | Description |
| --- | --- |
| `Validate(ctx, v) error` | Validate a struct by its `validate` tags; returns `*Error` on failure |
| `Error` | Failed validation; `Fields` holds the field errors |
| `FieldError` | One field's error: `Field`, `Rule`, `Message`, with json field names `field`, `rule`, `message` |
| `Validator() *validator.Validate` | The shared validator, for registering custom rules |
| `TranslationsFS() fs.FS` | The built-in translation files, for `mlang.Translator.Load` |

Full documentation:

```bash
go doc -all github.com/qq1060656096/drugox/mvalid
```

## Testing

```bash
go test ./mvalid/...
```

`ExampleValidate` in `example_test.go` has `// Output:` and runs as a test.

`TestTranslationsComplete` checks that `translations/zh-CN.toml` matches the code: every `mlang.T` source text in the code has a non-empty translation, and every message in the translation file is a source text from the code. When you change or add a message, update the translation file too.

When business code asserts a validation error, ctx has no `Translator`, so the messages are the English source text:

```go
_, err := svc.Create(t.Context(), CreateInput{})
var ve *mvalid.Error
require.ErrorAs(t, err, &ve)
assert.Equal(t, []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title is required"}}, ve.Fields)
```
