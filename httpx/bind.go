package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/go-playground/validator/v10"

	"github.com/qq1060656096/drugox/mlang"
)

// MaxBodyBytes 是 Bind 允许的最大请求体字节数，超过时返回 400。
const MaxBodyBytes = 1 << 20

// errTrailingData 表示请求体里第一个 JSON 值后面还有其他数据。
var errTrailingData = errors.New("httpx: unexpected data after json value")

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

// Validator 返回 Bind、Validate 共用的校验器，可以在启动时注册自定义规则。
// 自定义规则的提示语是 "{{.Field}} is invalid"。
func Validator() *validator.Validate {
	return validate
}

// Bind 把请求体按 JSON 解码到 v（v 必须是指针），v 指向结构体时再用 Validate 校验。
//
// 请求体为空、不是合法 JSON、有未知字段、类型不对、超过 MaxBodyBytes 时返回 400 的 *Error，
// 说明已用 mlang.T 翻译；校验不通过时返回 *ValidationError。
func Bind(r *http.Request, v any) error {
	if err := decodeJSON(r, v); err != nil {
		return err
	}
	if t := reflect.TypeOf(v); t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return nil // map、切片等只解码，不校验
	}
	return Validate(r.Context(), v)
}

// Decode 用 Bind 把请求体解码到新的 T 并返回，T 通常是结构体。
func Decode[T any](r *http.Request) (T, error) {
	var v T
	err := Bind(r, &v)
	return v, err
}

// Validate 用 Validator 校验结构体 v（或指向结构体的指针），用于校验查询参数等非请求体数据。
// 校验不通过时返回 *ValidationError，提示语用 ctx 里的语言翻译；
// v 不是结构体时返回 *validator.InvalidValidationError。
func Validate(ctx context.Context, v any) error {
	err := validate.StructCtx(ctx, v)
	var errs validator.ValidationErrors
	if !errors.As(err, &errs) {
		return err
	}
	fields := make([]FieldError, len(errs))
	for i, fe := range errs {
		fields[i] = fieldError(ctx, fe)
	}
	return &ValidationError{Fields: fields}
}

// decodeJSON 把 r 的请求体解码到 v，出错时返回 400 的 *Error；v 不能解码时原样返回错误。
func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return bodyError(r.Context(), io.EOF)
	}
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, MaxBodyBytes))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		// 只允许一个 JSON 值，后面只能是空白
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return nil
		}
		if err == nil {
			err = errTrailingData
		}
	}
	if _, ok := errors.AsType[*json.InvalidUnmarshalError](err); ok {
		return err // v 不是非 nil 指针，是调用方的错误
	}
	return bodyError(r.Context(), err)
}

// bodyError 把解码请求体的错误转成 400 的 *Error，说明用 ctx 里的语言翻译。
func bodyError(ctx context.Context, err error) *Error {
	var (
		detail    string
		maxErr    *http.MaxBytesError
		typeErr   *json.UnmarshalTypeError
		syntaxErr *json.SyntaxError
	)
	field, unknown := unknownField(err)
	switch {
	case errors.As(err, &maxErr):
		detail = mlang.T(ctx, "Request body must not exceed {{.Limit}} bytes", map[string]any{"Limit": maxErr.Limit})
	case errors.As(err, &typeErr) && typeErr.Field != "":
		detail = mlang.T(ctx, "Field {{.Field}} has an invalid type", map[string]any{"Field": typeErr.Field})
	case unknown:
		detail = mlang.T(ctx, "Request body contains unknown field {{.Field}}", map[string]any{"Field": field})
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, errTrailingData):
		detail = mlang.T(ctx, "Request body is not valid JSON")
	case errors.Is(err, io.EOF):
		detail = mlang.T(ctx, "Request body is empty")
	default: // 如字段类型自定义的 UnmarshalJSON 返回的错误
		detail = mlang.T(ctx, "Request body is invalid")
	}
	return &Error{Status: http.StatusBadRequest, Detail: detail, Err: err}
}

// unknownField 从 DisallowUnknownFields 产生的错误里取出未知字段名。
// encoding/json 没有为它定义错误类型，只能解析错误文本 `json: unknown field "name"`。
func unknownField(err error) (string, bool) {
	quoted, ok := strings.CutPrefix(err.Error(), "json: unknown field ")
	if !ok {
		return "", false
	}
	field, err := strconv.Unquote(quoted)
	return field, err == nil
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
