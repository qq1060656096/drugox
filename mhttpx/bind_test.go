package mhttpx

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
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
		{name: "nested unknown field", body: `{"name":"a","author":{"name":"b","nick":"c"}}`, wantDetail: "Request body contains unknown field author.nick"},
		{name: "field type", body: `{"name":"a","age":"ten"}`, wantDetail: "Field age has an invalid type"},
		{name: "nested field type", body: `{"name":"a","author":{"name":1}}`, wantDetail: "Field author.name has an invalid type"},
		{name: "element type", body: `{"name":"a","tags":["x",true]}`, wantDetail: "Field tags[1] has an invalid type"},
		{name: "body type", body: `["a"]`, wantDetail: "Request body is invalid"},
		{name: "nul in a string", body: `{"name":"a\u0000b"}`, wantDetail: "Request body must not contain the NUL character (U+0000)"},
		{name: "nul in a nested string", body: `{"name":"a","tags":["x","\u0000"]}`, wantDetail: "Request body must not contain the NUL character (U+0000)"},
		{name: "nul after an escaped backslash", body: `{"name":"a\\\u0000"}`, wantDetail: "Request body must not contain the NUL character (U+0000)"},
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

// TestBindBackslashU0000 检查写着 \u0000 这几个字（反斜杠本身被转义）的字符串不算空字符。
func TestBindBackslashU0000(t *testing.T) {
	var in testInput
	require.NoError(t, ReadJSON(newRequest(t.Context(), `{"name":"a\\u0000","email":"\\\\u0000"}`), &in))
	assert.Equal(t, `a\u0000`, in.Name)
	assert.Equal(t, `\\u0000`, in.Email)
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
		want []mvalid.FieldError
	}{
		{
			name: "source language",
			ctx:  t.Context(),
			want: []mvalid.FieldError{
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
			want: []mvalid.FieldError{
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

			var ve *mvalid.Error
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
		Errors: []mvalid.FieldError{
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

func TestReadJSON(t *testing.T) {
	var in testInput
	require.NoError(t, ReadJSON(newRequest(t.Context(), `{"name":"","age":200}`), &in), "ReadJSON does not validate")
	assert.Equal(t, testInput{Age: 200}, in)

	err := ReadJSON(newRequest(t.Context(), `{"name":"a","extra":1}`), &in)
	var he *Error
	require.ErrorAs(t, err, &he)
	assert.Equal(t, http.StatusBadRequest, he.Status)
	assert.Equal(t, "Request body contains unknown field extra", he.Detail)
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

func TestFieldPath(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"age", "age"},
		{"author.name", "author.name"},
		{"tags.0", "tags[0]"},
		{"items.12.sku", "items[12].sku"},
		{"grid.1.2", "grid[1][2]"},
		{"m.k", "m.k"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, fieldPath(tt.in), "fieldPath(%q)", tt.in)
	}
}
