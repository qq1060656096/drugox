package biz

import (
	"context"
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

// savingRepo 是只记录保存的 BookRepo：Save、SaveIfAbsent 记下收到的书。其他行为由 data 包的测试覆盖。
type savingRepo struct {
	BookRepo
	saved []Book
}

func (r *savingRepo) Save(_ context.Context, b *Book) (*Book, error) {
	r.saved = append(r.saved, *b)
	return b, nil
}

func (r *savingRepo) SaveIfAbsent(_ context.Context, b *Book) (bool, error) {
	r.saved = append(r.saved, *b)
	return true, nil
}

// TestRegisterBook 检查登记前的规范化和校验：两种登记方式一样，不合法时不保存。
func TestRegisterBook(t *testing.T) {
	ctx := t.Context()
	repo := &savingRepo{}
	uc := NewBookUsecase(repo)
	b, err := uc.RegisterBook(ctx, &Book{ISBN: "978-0-13-235088-4", Title: "  Clean Code  "})
	require.NoError(t, err)
	assert.Equal(t, Book{ISBN: "9780132350884", Title: "Clean Code", Copies: 1}, *b, "normalized, one copy by default")
	created, err := uc.RegisterBookIfAbsent(ctx, &Book{ISBN: "9780134190440", Title: "Refactoring", Copies: 2})
	require.NoError(t, err)
	assert.True(t, created)

	for _, tt := range []struct {
		name string
		book Book
		want []string
	}{
		{"isbn missing", Book{Title: "x"}, []string{"isbn:required"}},
		{"bad check digit", Book{ISBN: "9780132350885", Title: "x"}, []string{"isbn:isbn13"}},
		{"title missing", Book{ISBN: "9780132350884", Title: "  "}, []string{"title:required"}},
		{"too many copies", Book{ISBN: "9780132350884", Title: "x", Copies: 1001}, []string{"copies:max"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			for _, err := range []error{
				func() error { _, err := uc.RegisterBook(ctx, &tt.book); return err }(),
				func() error { _, err := uc.RegisterBookIfAbsent(ctx, &tt.book); return err }(),
			} {
				ve, ok := err.(*mvalid.Error)
				require.True(t, ok, "want *mvalid.Error, got %v", err)
				var got []string
				for _, f := range ve.Fields {
					got = append(got, f.Field+":"+f.Rule)
				}
				assert.Equal(t, tt.want, got)
			}
		})
	}
	assert.Len(t, repo.saved, 2, "invalid books are not saved")
}
