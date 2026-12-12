package httpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/go-playground/validator/v10"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// testAuthor 是测试用的嵌套结构体。
type testAuthor struct {
	Name string `json:"name" validate:"required"`
}

// testInput 是测试用的请求体。
type testInput struct {
	Name   string      `json:"name" validate:"required,max=10"`
	Email  string      `json:"email,omitempty" validate:"omitempty,email"`
	Age    int         `json:"age" validate:"gte=0,lte=150"`
	Tags   []string    `json:"tags" validate:"max=2,dive,min=1"`
	Author *testAuthor `json:"author"`
}

// newRequest 用 ctx 创建请求体为 body 的 POST 请求。
func newRequest(ctx context.Context, body string) *http.Request {
	return httptest.NewRequestWithContext(ctx, http.MethodPost, "/articles", strings.NewReader(body))
}

func TestBindBadRequest(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantDetail string
	}{
		{name: "empty", body: "", wantDetail: "Request body is empty"},
		{name: "whitespace only", body: " \n\t", wantDetail: "Request body is empty"},
		{name: "truncated", body: `{"name":`, wantDetail: "Request body is not valid JSON"},
		{name: "syntax", body: `{name: "a"}`, wantDetail: "Request body is not valid JSON"},
		{name: "trailing value", body: `{"name":"a"} {"name":"b"}`, wantDetail: "Request body is not valid JSON"},
		{name: "trailing garbage", body: `{"name":"a"}]`, wantDetail: "Request body is not valid JSON"},
		{name: "unknown field", body: `{"name":"a","extra":1}`, wantDetail: "Request body contains unknown field extra"},
		{name: "field type", body: `{"name":"a","age":"ten"}`, wantDetail: "Field age has an invalid type"},
		{name: "nested field type", body: `{"name":"a","author":{"name":1}}`, wantDetail: "Field author.name has an invalid type"},
		{name: "body type", body: `["a"]`, wantDetail: "Request body is invalid"},
		{
			name:       "too large",
			body:       `{"name":"` + strings.Repeat("a", MaxBodyBytes) + `"}`,
			wantDetail: "Request body must not exceed 1048576 bytes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in testInput
			err := Bind(newRequest(t.Context(), tt.body), &in)

			var he *Error
			require.ErrorAs(t, err, &he)
			assert.Equal(t, http.StatusBadRequest, he.Status)
			assert.Equal(t, tt.wantDetail, he.Detail)
			assert.Error(t, he.Err, "the internal cause must be kept for logging")
		})
	}
}

func TestBindNilBody(t *testing.T) {
	r := newRequest(t.Context(), "")
	r.Body = nil
	var in testInput
	err := Bind(r, &in)

	var he *Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, "Request body is empty", he.Detail)
}

func TestBindBadRequestTranslated(t *testing.T) {
	var in testInput
	err := Bind(newRequest(zhContext(t), `{"extra":1}`), &in)

	var he *Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, "请求体包含未知字段 extra", he.Detail)
}

func TestBindValidation(t *testing.T) {
	body := `{"name":"","email":"bad","age":200,"tags":["a","","c"],"author":{"name":""}}`
	tests := []struct {
		name string
		ctx  context.Context
		want []FieldError
	}{
		{
			name: "source language",
			ctx:  t.Context(),
			want: []FieldError{
				{Field: "name", Rule: "required", Message: "name is required"},
				{Field: "email", Rule: "email", Message: "email must be a valid email address"},
				{Field: "age", Rule: "lte", Message: "age must be at most 150"},
				{Field: "tags", Rule: "max", Message: "tags item count must be at most 2"},
				{Field: "author.name", Rule: "required", Message: "author.name is required"},
			},
		},
		{
			name: "zh-CN",
			ctx:  zhContext(t),
			want: []FieldError{
				{Field: "name", Rule: "required", Message: "name 不能为空"},
				{Field: "email", Rule: "email", Message: "email 必须是有效的邮箱地址"},
				{Field: "age", Rule: "lte", Message: "age 不能大于 150"},
				{Field: "tags", Rule: "max", Message: "tags 最多只能有 2 项"},
				{Field: "author.name", Rule: "required", Message: "author.name 不能为空"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var in testInput
			err := Bind(newRequest(tt.ctx, body), &in)

			var ve *ValidationError
			require.ErrorAs(t, err, &ve)
			assert.Equal(t, tt.want, ve.Fields)
		})
	}
}

func TestBindValidationResponse(t *testing.T) {
	h := Handle(func(w http.ResponseWriter, r *http.Request) error {
		in, err := Decode[testInput](r)
		if err != nil {
			return err
		}
		return WriteJSON(w, http.StatusCreated, in)
	})
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, newRequest(zhContext(t), `{"tags":["a",""]}`))

	assert.Equal(t, http.StatusUnprocessableEntity, rec.Code)
	assert.Equal(t, Problem{
		Type: "about:blank", Title: "请求数据校验失败", Status: http.StatusUnprocessableEntity, Instance: "/articles",
		Errors: []FieldError{
			{Field: "name", Rule: "required", Message: "name 不能为空"},
			{Field: "tags[1]", Rule: "min", Message: "tags[1] 长度不能少于 1 个字符"},
		},
	}, decodeProblem(t, rec))
}

func TestDecode(t *testing.T) {
	in, err := Decode[testInput](newRequest(t.Context(), `{"name":"go","age":18,"tags":["a"],"author":{"name":"rob"}}`))
	require.NoError(t, err)
	assert.Equal(t, testInput{Name: "go", Age: 18, Tags: []string{"a"}, Author: &testAuthor{Name: "rob"}}, in)
}

func TestBindNonStruct(t *testing.T) {
	var m map[string]int
	require.NoError(t, Bind(newRequest(t.Context(), `{"a":1}`), &m))
	assert.Equal(t, map[string]int{"a": 1}, m)
}

func TestBindInvalidTarget(t *testing.T) {
	err := Bind(newRequest(t.Context(), `{"name":"go"}`), testInput{})
	require.Error(t, err)
	var he *Error
	assert.NotErrorAs(t, err, &he, "passing a non-pointer is a caller error, not a 400")
}

func TestBindReadError(t *testing.T) {
	errRead := errors.New("read failed")
	r := newRequest(t.Context(), "")
	r.Body = io.NopCloser(iotest.ErrReader(errRead))
	var in testInput
	err := Bind(r, &in)

	var he *Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, "Request body is invalid", he.Detail)
	assert.ErrorIs(t, err, errRead)
}

func TestValidate(t *testing.T) {
	type query struct {
		Page int    `json:"page" validate:"min=1"`
		Sort string `json:"sort" validate:"omitempty,oneof=asc desc"`
	}
	tests := []struct {
		name string
		v    any
		want []FieldError // 为 nil 表示通过
	}{
		{name: "valid", v: query{Page: 1, Sort: "asc"}},
		{name: "valid pointer", v: &query{Page: 2}},
		{
			name: "invalid",
			v:    query{Page: 0, Sort: "random"},
			want: []FieldError{
				{Field: "page", Rule: "min", Message: "page must be at least 1"},
				{Field: "sort", Rule: "oneof", Message: "sort must be one of: asc, desc"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(t.Context(), tt.v)
			if tt.want == nil {
				assert.NoError(t, err)
				return
			}
			var ve *ValidationError
			require.ErrorAs(t, err, &ve)
			assert.Equal(t, tt.want, ve.Fields)
		})
	}
}

func TestValidateNotStruct(t *testing.T) {
	err := Validate(t.Context(), "text")
	var ive *validator.InvalidValidationError
	assert.ErrorAs(t, err, &ive)
}

func TestValidatorShared(t *testing.T) {
	assert.Same(t, Validator(), Validator())
}

func TestMessages(t *testing.T) {
	tests := []struct {
		name   string
		v      any
		want   string
		wantZH string
	}{
		{
			name: "required",
			v: struct {
				F string `json:"f" validate:"required"`
			}{},
			want: "f is required", wantZH: "f 不能为空",
		},
		{
			name: "email",
			v: struct {
				F string `json:"f" validate:"email"`
			}{"x"},
			want: "f must be a valid email address", wantZH: "f 必须是有效的邮箱地址",
		},
		{
			name: "url",
			v: struct {
				F string `json:"f" validate:"url"`
			}{"x"},
			want: "f must be a valid URL", wantZH: "f 必须是有效的 URL",
		},
		{
			name: "uuid",
			v: struct {
				F string `json:"f" validate:"uuid"`
			}{"x"},
			want: "f must be a valid UUID", wantZH: "f 必须是有效的 UUID",
		},
		{
			name: "min length",
			v: struct {
				F string `json:"f" validate:"min=2"`
			}{"a"},
			want: "f length must be at least 2", wantZH: "f 长度不能少于 2 个字符",
		},
		{
			name: "min count",
			v: struct {
				F []int `json:"f" validate:"min=1"`
			}{},
			want: "f item count must be at least 1", wantZH: "f 至少要有 1 项",
		},
		{
			name: "min value",
			v: struct {
				F int `json:"f" validate:"min=1"`
			}{},
			want: "f must be at least 1", wantZH: "f 不能小于 1",
		},
		{
			name: "gte value",
			v: struct {
				F float64 `json:"f" validate:"gte=1.5"`
			}{1},
			want: "f must be at least 1.5", wantZH: "f 不能小于 1.5",
		},
		{
			name: "max length",
			v: struct {
				F string `json:"f" validate:"max=2"`
			}{"abc"},
			want: "f length must be at most 2", wantZH: "f 长度不能超过 2 个字符",
		},
		{
			name: "max count",
			v: struct {
				F map[string]int `json:"f" validate:"max=1"`
			}{map[string]int{"a": 1, "b": 2}},
			want: "f item count must be at most 1", wantZH: "f 最多只能有 1 项",
		},
		{
			name: "lte value",
			v: struct {
				F int `json:"f" validate:"lte=4"`
			}{5},
			want: "f must be at most 4", wantZH: "f 不能大于 4",
		},
		{
			name: "len length",
			v: struct {
				F string `json:"f" validate:"len=2"`
			}{"abc"},
			want: "f length must be 2", wantZH: "f 长度必须是 2 个字符",
		},
		{
			name: "len count",
			v: struct {
				F [3]int `json:"f" validate:"len=2"`
			}{},
			want: "f item count must be 2", wantZH: "f 必须正好有 2 项",
		},
		{
			name: "len value",
			v: struct {
				F int `json:"f" validate:"len=2"`
			}{3},
			want: "f must be equal to 2", wantZH: "f 必须等于 2",
		},
		{
			name: "gt length",
			v: struct {
				F string `json:"f" validate:"gt=2"`
			}{"ab"},
			want: "f length must be greater than 2", wantZH: "f 长度必须多于 2 个字符",
		},
		{
			name: "gt count",
			v: struct {
				F []int `json:"f" validate:"gt=0"`
			}{[]int{}},
			want: "f item count must be greater than 0", wantZH: "f 必须多于 0 项",
		},
		{
			name: "gt value",
			v: struct {
				F int `json:"f" validate:"gt=1"`
			}{1},
			want: "f must be greater than 1", wantZH: "f 必须大于 1",
		},
		{
			name: "lt length",
			v: struct {
				F string `json:"f" validate:"lt=3"`
			}{"abc"},
			want: "f length must be less than 3", wantZH: "f 长度必须少于 3 个字符",
		},
		{
			name: "lt count",
			v: struct {
				F []int `json:"f" validate:"lt=1"`
			}{[]int{1}},
			want: "f item count must be less than 1", wantZH: "f 必须少于 1 项",
		},
		{
			name: "lt value",
			v: struct {
				F int `json:"f" validate:"lt=3"`
			}{3},
			want: "f must be less than 3", wantZH: "f 必须小于 3",
		},
		{
			name: "oneof",
			v: struct {
				F string `json:"f" validate:"oneof=red green"`
			}{"x"},
			want: "f must be one of: red, green", wantZH: "f 必须是以下值之一：red, green",
		},
		{
			name: "numeric",
			v: struct {
				F string `json:"f" validate:"numeric"`
			}{"abc"},
			want: "f must be a number", wantZH: "f 必须是数字",
		},
		{
			name: "alphanum",
			v: struct {
				F string `json:"f" validate:"alphanum"`
			}{"a-b"},
			want: "f must contain only letters and numbers", wantZH: "f 只能包含字母和数字",
		},
		{
			name: "datetime",
			v: struct {
				F string `json:"f" validate:"datetime=2006-01-02"`
			}{"x"},
			want: "f must be a date/time in the format 2006-01-02", wantZH: "f 必须是 2006-01-02 格式的日期时间",
		},
		{
			name: "other rule",
			v: struct {
				F string `json:"f" validate:"hexcolor"`
			}{"x"},
			want: "f is invalid", wantZH: "f 无效",
		},
		{
			name: "json omitempty option",
			v: struct {
				F string `json:"f,omitempty" validate:"required"`
			}{},
			want: "f is required", wantZH: "f 不能为空",
		},
		{
			name: "json ignored uses field name",
			v: struct {
				F string `json:"-" validate:"required"`
			}{},
			want: "F is required", wantZH: "F 不能为空",
		},
		{
			name: "no json tag uses field name",
			v: struct {
				F string `validate:"required"`
			}{},
			want: "F is required", wantZH: "F 不能为空",
		},
	}
	zh := zhContext(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, validateMessage(t, t.Context(), tt.v))
			assert.Equal(t, tt.wantZH, validateMessage(t, zh, tt.v))
		})
	}
}

// validateMessage 校验 v，要求只有一个字段错误，返回它的提示语。
func validateMessage(t *testing.T, ctx context.Context, v any) string {
	t.Helper()
	var ve *ValidationError
	require.ErrorAs(t, Validate(ctx, v), &ve)
	require.Len(t, ve.Fields, 1)
	return ve.Fields[0].Message
}
