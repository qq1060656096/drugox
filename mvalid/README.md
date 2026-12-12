# mvalid

简体中文 | [English](README.en.md)

`mvalid` 包按结构体的 `validate` 标签校验数据（用 [validator](https://github.com/go-playground/validator)），提示语用 `mlang.T` 翻译，自带中文翻译。它不依赖 HTTP：HTTP 处理器、命令行、队列消费者、常驻任务都能用它校验输入。校验失败返回 `*mvalid.Error`，由各入口决定怎么输出，比如 [mhttpx](../mhttpx/README.md) 的 `WriteError` 把它写成 422 和字段错误列表。

```go
import "github.com/qq1060656096/drugox/mvalid"
```

业务代码最常用的是这几个：

| 名称 | 用途 | Drupal |
| --- | --- | --- |
| `Validate(ctx, v)` | 按 `validate` 标签校验结构体 | `$entity->validate()` |
| `*Error`、`FieldError` | 校验失败，`Fields` 是每个没通过的字段 | `ConstraintViolationList` |
| `Validator()` | 共用的校验器，用来注册自定义规则 | Constraint 插件 |

用 `app` 包启动的项目不用自己加载翻译：`app` 在 mhttpx 之后、模块之前加载 mvalid 自带的翻译。`mhttpx.Bind`、`mhttpx.Decode` 解码请求体后也是用它校验。

## 特点

- **和调用方式无关**：只依赖 ctx 和结构体，校验写在模块的应用层（service）里，HTTP、命令行、队列等各个入口的输入都经过同样的规则。
- **字段名和接口一致**：字段名用 json 标签名，嵌套字段如 `author.name`、`items[0].sku`。
- **提示语多语言**：常用规则都有专门的提示语，按 ctx 里的语言翻译，自带中文翻译。
- **错误只有一种**：校验失败总是 `*Error`，入口用 `errors.As` 判断，再按自己的方式输出。

## 快速开始

```go
type CreateArticleInput struct {
	Title  string `json:"title" validate:"required,max=200"`
	Status string `json:"status" validate:"omitempty,oneof=draft published"`
}

func (s *ArticleService) Create(ctx context.Context, in CreateArticleInput) (Output, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err // *mvalid.Error
	}
	// ……调用业务逻辑
}
```

入口按自己的方式输出错误。HTTP 处理器直接返回，`mhttpx.WriteError` 写成 422：

```json
{"type":"about:blank","title":"Unprocessable Entity","status":422,"instance":"/articles","errors":[{"field":"title","rule":"required","message":"title is required"},{"field":"status","rule":"oneof","message":"status must be one of: draft, published"}]}
```

命令行可以逐条打印提示语：

```go
var ve *mvalid.Error
if errors.As(err, &ve) {
	for _, f := range ve.Fields {
		fmt.Fprintln(os.Stderr, f.Message)
	}
}
```

## 校验规则

结构体字段用 `validate` 标签写规则，语法见 [validator 文档](https://pkg.go.dev/github.com/go-playground/validator/v10)：

```go
type CreateArticleInput struct {
	Title  string   `json:"title" validate:"required,max=200"`
	Email  string   `json:"email" validate:"omitempty,email"`
	Status string   `json:"status" validate:"oneof=draft published"`
	Tags   []string `json:"tags" validate:"max=5,dive,min=1"`
	Author Author   `json:"author"`
}
```

- 字段名用 json 标签名，嵌套字段如 `author.name`、`items[0].sku`；json 标签是 `-` 或没写名字时用 Go 字段名。
- 开启了 `WithRequiredStructEnabled`：结构体类型的字段也可以用 `required`。
- `v` 可以是结构体或指向结构体的指针；校验不通过返回 `*Error`，`Fields` 按字段顺序列出每个没通过的字段。
- `v` 不是结构体（或指向结构体的指针）时返回 `*validator.InvalidValidationError`，这是调用方的错误。

不是从 JSON 解出来的数据（查询参数、命令行参数等）也一样，先填进结构体再校验，字段名仍然用 json 标签名：

```go
type ListQuery struct {
	Page int `json:"page" validate:"omitempty,min=1"`
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

if err := mvalid.Validate(ctx, ListQuery{Page: page, Size: size}); err != nil {
	return err
}
```

## 自定义规则

`Validator()` 返回 `Validate` 使用的共享 `*validator.Validate`（`mhttpx.Bind` 也用它），在启动时注册规则：

```go
err := mvalid.Validator().RegisterValidation("slug", func(fl validator.FieldLevel) bool {
	return slugRE.MatchString(fl.Field().String())
})
```

自定义规则的提示语是 `{{.Field}} is invalid`，如 `slug is invalid`。

## 提示语

这些规则有专门的提示语，其他规则（包括自定义规则）用 `{{.Field}} is invalid`：

| 规则 | 提示语（英文原文） |
| --- | --- |
| `required` | `{{.Field}} is required` |
| `email`、`url`、`uuid` | `{{.Field}} must be a valid email address`、`... a valid URL`、`... a valid UUID` |
| `min`、`gte` | `{{.Field}} must be at least {{.Param}}` |
| `max`、`lte` | `{{.Field}} must be at most {{.Param}}` |
| `len` | `{{.Field}} must be equal to {{.Param}}` |
| `gt`、`lt` | `{{.Field}} must be greater than {{.Param}}`、`... less than {{.Param}}` |
| `oneof` | `{{.Field}} must be one of: {{.Param}}`，选项用 `, ` 连接 |
| `numeric` | `{{.Field}} must be a number` |
| `alphanum` | `{{.Field}} must contain only letters and numbers` |
| `datetime` | `{{.Field}} must be a date/time in the format {{.Param}}` |

`min`、`max`、`len`、`gte`、`lte`、`gt`、`lt` 按字段类型用不同的提示语：上表是数值的；字符串比较长度，如 `{{.Field}} length must be at least {{.Param}}`；切片、数组、map 比较元素个数，如 `{{.Field}} item count must be at most {{.Param}}`。

模板数据 `Field` 是字段名（如 `author.name`），`Param` 是规则参数（如 `max=200` 的 `200`）。

## 翻译

提示语用 `mlang.T` 翻译，语言由 ctx 决定，ctx 里没有 `Translator` 时输出英文原文：

- HTTP 请求要先经过 `Translator.Middleware`；
- 用 `app` 执行的模块命令，`cmd.Context()` 里已经放好 `a.Lang`，按 `lang.default_language` 翻译；
- 其他入口（队列消费者、常驻任务）用 `mlang.WithTranslator(ctx, tr)` 放进 ctx。

mvalid 自带中文翻译（`zh-CN.toml`），用 `TranslationsFS()` 取。按"框架 → 模块 → 项目"的顺序在模块之前加载，模块和项目的翻译文件可以覆盖同一条原文：

```go
for _, fsys := range []fs.FS{mhttpx.TranslationsFS(), mvalid.TranslationsFS(), articleFS, projectFS} {
	if err := tr.Load(fsys); err != nil {
		return err
	}
}
```

比如项目里想换个说法，在项目的 `translations/zh-CN.toml` 里写同一条原文：

```toml
["{{.Field}} is required"]
other = "请填写 {{.Field}}"
```

其他语言由项目自己翻译，原文见 `translations/zh-CN.toml`。

## 和 Drupal 的对应关系

| Drupal | mvalid |
| --- | --- |
| 字段约束（Constraint）、`$entity->validate()` | `validate` 标签、`Validate` |
| `ConstraintViolationList` | `*Error` 的 `Fields` |
| `ConstraintViolation` 的属性路径和提示语 | `FieldError` 的 `Field`、`Message` |
| Constraint 插件 | `Validator().RegisterValidation` |

Drupal 的约束挂在实体字段上，保存实体前校验；这里的规则写在入口共用的输入结构体上，由应用层在调用业务逻辑前校验。

## 错误处理

| 错误 | 场景 |
| --- | --- |
| `*Error` | 校验不通过，`Fields` 是每个字段的 `Field`、`Rule`、`Message` |
| `*validator.InvalidValidationError` | `v` 不是结构体，调用方的错误 |

`*Error` 用 `errors.As` 判断，包装过也可以。错误文本以 `mvalid:` 开头，列出字段和规则，如 `mvalid: validation failed: title (required), tags[0] (min)`；给人看的提示语在 `Fields` 的 `Message` 里。

## API 一览

| 名称 | 说明 |
| --- | --- |
| `Validate(ctx, v) error` | 按 `validate` 标签校验结构体，失败时返回 `*Error` |
| `Error` | 校验失败，`Fields` 是字段错误 |
| `FieldError` | 一个字段的错误：`Field`、`Rule`、`Message`，json 字段名是 `field`、`rule`、`message` |
| `Validator() *validator.Validate` | 共用的校验器，用来注册自定义规则 |
| `TranslationsFS() fs.FS` | 自带的翻译文件，交给 `mlang.Translator.Load` |

完整文档：

```bash
go doc -all github.com/qq1060656096/drugox/mvalid
```

## 测试

```bash
go test ./mvalid/...
```

`example_test.go` 里的 `ExampleValidate` 带 `// Output:`，会作为测试运行。

`TestTranslationsComplete` 检查 `translations/zh-CN.toml` 和代码一致：代码里每条 `mlang.T` 原文都有非空翻译，翻译文件里每条消息都是代码里的原文。改了或新增提示语时，同时改翻译文件。

业务代码里断言校验错误时，ctx 里没有 `Translator`，提示语是英文原文：

```go
_, err := svc.Create(t.Context(), CreateInput{})
var ve *mvalid.Error
require.ErrorAs(t, err, &ve)
assert.Equal(t, []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title is required"}}, ve.Fields)
```
