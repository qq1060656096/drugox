package biz

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// TestNormalizeISBN 检查去掉空格和连字符后同一本书的不同写法相同。
func TestNormalizeISBN(t *testing.T) {
	assert.Equal(t, "9780132350884", NormalizeISBN("978-0-13-235088-4"))
	assert.Equal(t, "9780132350884", NormalizeISBN(" 978 0132 350884 "))
	assert.Equal(t, "invalid", NormalizeISBN("invalid"))
}

// TestValidISBN 检查 ISBN-13 的长度、数字和校验码。
func TestValidISBN(t *testing.T) {
	for isbn, want := range map[string]bool{
		"9780132350884": true,
		"9780134190440": true,
		"9780132350885": false, // 校验码不对
		"978013235088":  false, // 12 位
		"97801323508X4": false,
		"invalid":       false,
		"":              false,
	} {
		assert.Equal(t, want, ValidISBN(isbn), isbn)
	}
}

// recordingRepo 是只记录调用的 BookRepo：Save、SaveIfAbsent 记下收到的书，Update 记下要改的书，
// List 记下页码和每页条数。其他行为由 data 包的测试覆盖。
type recordingRepo struct {
	BookRepo
	saved   []Book
	updated []Book
	listed  [][2]int
}

func (r *recordingRepo) Save(_ context.Context, b *Book) (*Book, error) {
	r.saved = append(r.saved, *b)
	return b, nil
}

func (r *recordingRepo) SaveIfAbsent(_ context.Context, b *Book) (bool, error) {
	r.saved = append(r.saved, *b)
	return true, nil
}

func (r *recordingRepo) Update(_ context.Context, b *Book) (*Book, error) {
	r.updated = append(r.updated, *b)
	return b, nil
}

func (r *recordingRepo) List(_ context.Context, page, size int) ([]*Book, int64, error) {
	r.listed = append(r.listed, [2]int{page, size})
	return []*Book{{ID: 1}}, 1, nil
}

// fieldRules 返回校验错误 err 里的各个“字段:规则”，err 不是 *mvalid.Error 时测试失败。
func fieldRules(t *testing.T, err error) []string {
	t.Helper()
	ve, ok := err.(*mvalid.Error)
	require.True(t, ok, "want *mvalid.Error, got %v", err)
	var got []string
	for _, f := range ve.Fields {
		got = append(got, f.Field+":"+f.Rule)
	}
	return got
}

// TestNewBook 检查工厂造出的新书：ISBN、书名整理过，册数默认是 1，全部可借，还没有 ID 和时间。
func TestNewBook(t *testing.T) {
	ctx := t.Context()
	b, err := NewBook(ctx, RegisterBookParams{ISBN: "978-0-13-235088-4", Title: "  Clean Code  ", Copies: 3})
	require.NoError(t, err)
	assert.Equal(t, Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 3, Available: 3}, *b, "all copies of a new book are available")

	b, err = NewBook(ctx, RegisterBookParams{ISBN: "9780132350884", Title: "Clean Code"})
	require.NoError(t, err)
	assert.Equal(t, [2]int{1, 1}, [2]int{b.Copies, b.Available}, "one copy by default")

	_, err = NewBook(ctx, RegisterBookParams{ISBN: "9780132350885", Title: "x"})
	assert.Equal(t, []string{"isbn:isbn13"}, fieldRules(t, err))
}

// TestRegisterBook 检查登记前的规范化和校验：两种登记方式一样，不合法时不保存。
func TestRegisterBook(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewBookUsecase(repo)
	b, err := uc.RegisterBook(ctx, RegisterBookParams{ISBN: "978-0-13-235088-4", Title: "  Clean Code  "})
	require.NoError(t, err)
	assert.Equal(t, Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 1, Available: 1}, *b, "normalized, one copy by default")
	created, err := uc.RegisterBookIfAbsent(ctx, RegisterBookParams{ISBN: "9780134190440", Title: "Refactoring", Copies: 2})
	require.NoError(t, err)
	assert.True(t, created)
	assert.Equal(t, 2, repo.saved[1].Available, "all copies of a new book are available")

	for _, tt := range []struct {
		name   string
		params RegisterBookParams
		want   []string
	}{
		{"isbn missing", RegisterBookParams{Title: "x"}, []string{"isbn:required"}},
		{"bad check digit", RegisterBookParams{ISBN: "9780132350885", Title: "x"}, []string{"isbn:isbn13"}},
		{"title missing", RegisterBookParams{ISBN: "9780132350884", Title: "  "}, []string{"title:required"}},
		{"too many copies", RegisterBookParams{ISBN: "9780132350884", Title: "x", Copies: 1001}, []string{"copies:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, err := range []error{
				func() error { _, err := uc.RegisterBook(ctx, tt.params); return err }(),
				func() error { _, err := uc.RegisterBookIfAbsent(ctx, tt.params); return err }(),
			} {
				assert.Equal(t, tt.want, fieldRules(t, err))
			}
		})
	}
	assert.Len(t, repo.saved, 2, "invalid books are not saved")
}

// TestUpdateBook 检查修改前的整理和校验：书名去掉首尾空白，册数为 0 时原样交给仓储（不改册数），不合法时不修改。
func TestUpdateBook(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewBookUsecase(repo)
	_, err := uc.UpdateBook(ctx, UpdateBookParams{ID: 7, Title: "  Clean Code, 2nd  "})
	require.NoError(t, err)
	_, err = uc.UpdateBook(ctx, UpdateBookParams{ID: 7, Title: "Clean Code", Copies: 1000})
	require.NoError(t, err)
	assert.Equal(t, []Book{{ID: 7, Title: "Clean Code, 2nd"}, {ID: 7, Title: "Clean Code", Copies: 1000}}, repo.updated)

	for _, tt := range []struct {
		name   string
		params UpdateBookParams
		want   []string
	}{
		{"title missing", UpdateBookParams{ID: 7, Title: "  "}, []string{"title:required"}},
		{"title too long", UpdateBookParams{ID: 7, Title: strings.Repeat("x", 201)}, []string{"title:max"}},
		{"negative copies", UpdateBookParams{ID: 7, Title: "x", Copies: -1}, []string{"copies:min"}},
		{"too many copies", UpdateBookParams{ID: 7, Title: "x", Copies: 1001}, []string{"copies:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdateBook(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
	assert.Len(t, repo.updated, 2, "invalid changes are not saved")
}

// TestListBook 检查分页的默认值和校验：页码为 0 时是 1，每页条数为 0 时是 20，返回的是填了默认值之后的；
// 不合法时不查询。
func TestListBook(t *testing.T) {
	ctx := t.Context()
	repo := &recordingRepo{}
	uc := NewBookUsecase(repo)
	page, err := uc.ListBook(ctx, ListBookParams{})
	require.NoError(t, err)
	assert.Equal(t, [2]int{1, 20}, [2]int{page.Page, page.Size}, "defaults")
	assert.EqualValues(t, 1, page.Total)
	assert.Len(t, page.Items, 1)
	page, err = uc.ListBook(ctx, ListBookParams{Page: 1000000, Size: 100})
	require.NoError(t, err)
	assert.Equal(t, [2]int{1000000, 100}, [2]int{page.Page, page.Size})
	assert.Equal(t, [][2]int{{1, 20}, {1000000, 100}}, repo.listed)

	for _, tt := range []struct {
		name   string
		params ListBookParams
		want   []string
	}{
		{"negative page", ListBookParams{Page: -1}, []string{"page:min"}},
		{"page too large", ListBookParams{Page: 1000001}, []string{"page:max"}},
		{"negative size", ListBookParams{Size: -1}, []string{"size:min"}},
		{"size too large", ListBookParams{Size: 101}, []string{"size:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.ListBook(ctx, tt.params)
			assert.Equal(t, tt.want, fieldRules(t, err))
		})
	}
	assert.Len(t, repo.listed, 2, "invalid pages are not queried")
}
