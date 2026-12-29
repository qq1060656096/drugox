package mvalid

import (
	"context"
	"errors"
	"reflect"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/qq1060656096/drugox/mlang"
)

// MaxFields 是 Error 里最多带的字段错误数。没限制长度的切片里每个元素都可能出错，不能都放进响应。
const MaxFields = 100

// validate 是共享的校验器，见 Validator。
var validate = newValidator()

// newValidator 创建用 json 标签名作为字段名的校验器。
func newValidator() *validator.Validate {
	v := validator.New(validator.WithRequiredStructEnabled())
	v.RegisterTagNameFunc(func(f reflect.StructField) string {
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			return "" // 返回空字符串时用 Go 字段名
		}
		return name
	})
	return v
}

// Validator 返回 Validate 使用的共享校验器，可以在启动时注册自定义规则。
// 自定义规则的提示语是 "{{.Field}} is invalid"。
func Validator() *validator.Validate {
	return validate
}

// Validate 用 Validator 按 validate 标签校验结构体 v（或指向结构体的指针）。
// 校验不通过时返回 *Error，提示语用 ctx 里的语言翻译，最多带前 MaxFields 个字段；
// v 不是结构体时返回 *validator.InvalidValidationError。
func Validate(ctx context.Context, v any) error {
	err := validate.StructCtx(ctx, v)
	var errs validator.ValidationErrors
	if !errors.As(err, &errs) {
		return err
	}
	fields := make([]FieldError, min(len(errs), MaxFields))
	for i := range fields {
		fields[i] = fieldError(ctx, errs[i])
	}
	return &Error{Fields: fields, Truncated: len(errs) > MaxFields}
}

// Error 是数据校验失败的错误。各入口自己决定怎么输出：mhttpx.WriteError 把它写成 422 和字段错误列表，
// 命令行可以逐条打印 Fields 里的提示语。
type Error struct {
	// Fields 是每个没通过校验的字段，提示语已翻译。
	Fields []FieldError
	// Truncated 为 true 时还有没通过的字段没放进 Fields。
	Truncated bool
}

// Error 返回列出字段和规则的错误文本，如 "mvalid: validation failed: name (required), email (email)"。
func (e *Error) Error() string {
	fields := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		fields[i] = f.Field + " (" + f.Rule + ")"
	}
	text := "mvalid: validation failed: " + strings.Join(fields, ", ")
	if e.Truncated {
		text += ", and more"
	}
	return text
}

// FieldError 是一个字段的校验错误。
type FieldError struct {
	// Field 是字段路径，用 json 标签名，嵌套字段如 author.name、items[0].sku。
	Field string `json:"field"`
	// Rule 是没通过的校验规则（validator 的 tag），如 required。
	Rule string `json:"rule"`
	// Message 是已翻译的提示语。
	Message string `json:"message"`
}

// fieldError 把 validator 的字段错误转成 FieldError，提示语用 ctx 里的语言翻译。
func fieldError(ctx context.Context, fe validator.FieldError) FieldError {
	// Namespace 形如 CreateInput.author.name，去掉开头的结构体名
	field := fe.Namespace()
	if _, rest, ok := strings.Cut(field, "."); ok {
		field = rest
	} else {
		field = fe.Field()
	}
	return FieldError{Field: field, Rule: fe.Tag(), Message: message(ctx, fe, field)}
}

// 规则比较的对象：min、max 等规则对字符串比较长度，对切片、数组、map 比较元素个数，
// 对其他类型比较数值，提示语不同。
const (
	sizeValue = iota
	sizeLength
	sizeCount
)

// message 返回规则没通过时的提示语。
//
// 每条提示语都必须写成 mlang.T 的字符串字面量（mlang/extract 靠扫描字面量提取），
// 所以用 switch 而不是 map；新增提示语时同时在 translations 里加上翻译。
func message(ctx context.Context, fe validator.FieldError, field string) string {
	data := map[string]any{"Field": field, "Param": fe.Param()}
	size := sizeValue
	switch fe.Kind() {
	case reflect.String:
		size = sizeLength
	case reflect.Slice, reflect.Array, reflect.Map:
		size = sizeCount
	}

	switch fe.Tag() {
	case "required":
		return mlang.T(ctx, "{{.Field}} is required", data)
	case "email":
		return mlang.T(ctx, "{{.Field}} must be a valid email address", data)
	case "url":
		return mlang.T(ctx, "{{.Field}} must be a valid URL", data)
	case "uuid":
		return mlang.T(ctx, "{{.Field}} must be a valid UUID", data)
	case "min", "gte":
		switch size {
		case sizeLength:
			return mlang.T(ctx, "{{.Field}} length must be at least {{.Param}}", data)
		case sizeCount:
			return mlang.T(ctx, "{{.Field}} item count must be at least {{.Param}}", data)
		}
		return mlang.T(ctx, "{{.Field}} must be at least {{.Param}}", data)
	case "max", "lte":
		switch size {
		case sizeLength:
			return mlang.T(ctx, "{{.Field}} length must be at most {{.Param}}", data)
		case sizeCount:
			return mlang.T(ctx, "{{.Field}} item count must be at most {{.Param}}", data)
		}
		return mlang.T(ctx, "{{.Field}} must be at most {{.Param}}", data)
	case "len":
		switch size {
		case sizeLength:
			return mlang.T(ctx, "{{.Field}} length must be {{.Param}}", data)
		case sizeCount:
			return mlang.T(ctx, "{{.Field}} item count must be {{.Param}}", data)
		}
		return mlang.T(ctx, "{{.Field}} must be equal to {{.Param}}", data)
	case "gt":
		switch size {
		case sizeLength:
			return mlang.T(ctx, "{{.Field}} length must be greater than {{.Param}}", data)
		case sizeCount:
			return mlang.T(ctx, "{{.Field}} item count must be greater than {{.Param}}", data)
		}
		return mlang.T(ctx, "{{.Field}} must be greater than {{.Param}}", data)
	case "lt":
		switch size {
		case sizeLength:
			return mlang.T(ctx, "{{.Field}} length must be less than {{.Param}}", data)
		case sizeCount:
			return mlang.T(ctx, "{{.Field}} item count must be less than {{.Param}}", data)
		}
		return mlang.T(ctx, "{{.Field}} must be less than {{.Param}}", data)
	case "oneof":
		data["Param"] = strings.Join(strings.Fields(fe.Param()), ", ")
		return mlang.T(ctx, "{{.Field}} must be one of: {{.Param}}", data)
	case "numeric":
		return mlang.T(ctx, "{{.Field}} must be a number", data)
	case "alphanum":
		return mlang.T(ctx, "{{.Field}} must contain only letters and numbers", data)
	case "datetime":
		return mlang.T(ctx, "{{.Field}} must be a date/time in the format {{.Param}}", data)
	}
	return mlang.T(ctx, "{{.Field}} is invalid", data)
}
