package mhttpx

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strconv"
	"strings"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

// MaxBodyBytes 是 ReadJSON、Bind 允许的最大请求体字节数，超过时返回 400。
const MaxBodyBytes = 1 << 20

// errTrailingData 表示请求体里第一个 JSON 值后面还有其他数据。
var errTrailingData = errors.New("mhttpx: unexpected data after json value")

// errNUL 表示请求体的字符串里有空字符 U+0000。
var errNUL = errors.New("mhttpx: a string contains the NUL character")

// Bind 用 ReadJSON 把请求体解码到 v（v 必须是指针），v 指向结构体时再用 mvalid.Validate 校验。
//
// 请求体有问题时返回 400 的 *Error（见 ReadJSON）；校验不通过时返回 *mvalid.Error，WriteError 把它写成 422。
// 输入交给业务层（如模块的 biz）校验时，用 ReadJSON 只解码，不要校验两遍。
func Bind(r *http.Request, v any) error {
	if err := ReadJSON(r, v); err != nil {
		return err
	}
	if t := reflect.TypeOf(v); t.Kind() != reflect.Pointer || t.Elem().Kind() != reflect.Struct {
		return nil // map、切片等只解码，不校验
	}
	return mvalid.Validate(r.Context(), v)
}

// Decode 用 Bind 把请求体解码到新的 T 并返回，T 通常是结构体。
func Decode[T any](r *http.Request) (T, error) {
	var v T
	err := Bind(r, &v)
	return v, err
}

// ReadJSON 把 r 的请求体按 JSON 解码到 v（v 必须是非 nil 指针），不校验。
// 不允许未知字段，最大 MaxBodyBytes，只能有一个 JSON 值。
//
// 字符串里不能有空字符 U+0000：文字里用不到它，PostgreSQL 也存不了，写进库时才报错。
//
// 请求体为空、不是合法 JSON、有未知字段、类型不对、字符串里有空字符、超过 MaxBodyBytes 时返回 400 的 *Error，
// 说明已用 mlang.T 翻译，里面的字段写完整路径（如 author.name、tags[0]）；v 不是非 nil 指针时原样返回 *json.InvalidUnmarshalError（调用方的错误，响应 500）。
func ReadJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return bodyError(r.Context(), io.EOF, "")
	}
	// read 留着读过的请求体：有未知字段时 encoding/json 只给最后一级的名字，要按它找出完整路径
	var read bytes.Buffer
	dec := json.NewDecoder(io.TeeReader(http.MaxBytesReader(nil, r.Body, MaxBodyBytes), &read))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		// 只允许一个 JSON 值，后面只能是空白
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			if hasNULEscape(read.Bytes()) {
				return bodyError(r.Context(), errNUL, "")
			}
			return nil
		}
		if err == nil {
			err = errTrailingData
		}
	}
	if _, ok := errors.AsType[*json.InvalidUnmarshalError](err); ok {
		return err // v 不是非 nil 指针，是调用方的错误
	}
	var path string
	if leaf, ok := unknownField(err); ok {
		path = cmp.Or(unknownFieldPath(read.Bytes(), reflect.TypeOf(v), leaf), leaf)
	}
	return bodyError(r.Context(), err, path)
}

// bodyError 把解码请求体的错误转成 400 的 *Error，说明用 ctx 里的语言翻译。
// 是未知字段的错误时，unknown 是这个字段的完整路径。
func bodyError(ctx context.Context, err error, unknown string) *Error {
	_, isUnknown := unknownField(err)
	var (
		detail    string
		maxErr    *http.MaxBytesError
		typeErr   *json.UnmarshalTypeError
		syntaxErr *json.SyntaxError
	)
	switch {
	case errors.As(err, &maxErr):
		detail = mlang.T(ctx, "Request body must not exceed {{.Limit}} bytes", map[string]any{"Limit": maxErr.Limit})
	case errors.As(err, &typeErr) && typeErr.Field != "":
		detail = mlang.T(ctx, "Field {{.Field}} has an invalid type", map[string]any{"Field": fieldPath(typeErr.Field)})
	case isUnknown:
		detail = mlang.T(ctx, "Request body contains unknown field {{.Field}}", map[string]any{"Field": unknown})
	case errors.Is(err, errNUL):
		detail = mlang.T(ctx, "Request body must not contain the NUL character (U+0000)")
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, errTrailingData):
		detail = mlang.T(ctx, "Request body is not valid JSON")
	case errors.Is(err, io.EOF):
		detail = mlang.T(ctx, "Request body is empty")
	default: // 如字段类型自定义的 UnmarshalJSON 返回的错误
		detail = mlang.T(ctx, "Request body is invalid")
	}
	return &Error{Status: http.StatusBadRequest, Detail: detail, Err: err}
}

// hasNULEscape 判断合法的 JSON 文本 b 里有没有写成 \u0000 的空字符。JSON 不许字符串里直接出现控制字符，
// 解码出来的空字符只可能是这么写的；\\u0000 是一个反斜杠后面跟着 u0000 这几个字，不算。
func hasNULEscape(b []byte) bool {
	for {
		i := bytes.Index(b, []byte(`\u0000`))
		if i < 0 {
			return false
		}
		// 前面有偶数个反斜杠时，这个反斜杠没有被转义
		n := 0
		for n < i && b[i-n-1] == '\\' {
			n++
		}
		if n%2 == 0 {
			return true
		}
		b = b[i+1:]
	}
}

// fieldPath 把 encoding/json 给的字段路径（如 items.0.sku）写成和 mvalid 一样的形式（items[0].sku）：
// 数字的一段是数组、切片的下标（或数字的 map 键），接在前一段后面写成 [n]。
func fieldPath(field string) string {
	var b strings.Builder
	for i, seg := range strings.Split(field, ".") {
		switch {
		case i > 0 && isIndex(seg):
			b.WriteString("[" + seg + "]")
		case i > 0:
			b.WriteString("." + seg)
		default:
			b.WriteString(seg)
		}
	}
	return b.String()
}

// isIndex 判断 seg 是不是非负整数。
func isIndex(seg string) bool {
	if seg == "" {
		return false
	}
	for _, r := range seg {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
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
