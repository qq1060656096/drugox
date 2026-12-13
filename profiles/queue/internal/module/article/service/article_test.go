package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/article/biz"
	"github.com/qq1060656096/drugox/profiles/queue/internal/module/article/biz/biztest"
)

// seed 是每个用例开始时库里的文章：ID 1、2、3。
var seed = []biz.Article{
	{Title: "First", Body: "one", Status: biz.StatusPublished},
	{Title: "Second", Body: "two", Status: biz.StatusDraft},
	{Title: "Third", Body: "three", Status: biz.StatusDraft},
}

// newService 用 repo 组装 usecase 和 ArticleService。
func newService(repo biz.ArticleRepo) *ArticleService {
	return NewArticleService(biz.NewArticleUsecase(repo))
}

// fieldErrors 要求 err 是 *mvalid.Error，返回它的字段错误。ctx 里没有翻译器，提示语是英文原文。
func fieldErrors(t *testing.T, err error) []mvalid.FieldError {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	return ve.Fields
}

// TestList 检查分页默认值、排序和查询参数校验。
func TestList(t *testing.T) {
	tests := []struct {
		name   string
		q      ListQuery
		want   ListOutput // 只比较 Total、Page、Size 和 IDs
		ids    []uint64
		errors []mvalid.FieldError // 不为空时要求校验失败
	}{
		{name: "defaults", want: ListOutput{Total: 3, Page: 1, Size: 20}, ids: []uint64{3, 2, 1}},
		{name: "second page", q: ListQuery{Page: 2, Size: 2}, want: ListOutput{Total: 3, Page: 2, Size: 2}, ids: []uint64{1}},
		{name: "beyond last page", q: ListQuery{Page: 9}, want: ListOutput{Total: 3, Page: 9, Size: 20}, ids: []uint64{}},
		{
			name: "invalid", q: ListQuery{Page: -1, Size: 101},
			errors: []mvalid.FieldError{
				{Field: "page", Rule: "min", Message: "page must be at least 1"},
				{Field: "size", Rule: "max", Message: "size must be at most 100"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, err := newService(biztest.NewRepo(seed...)).List(t.Context(), tt.q)
			if tt.errors != nil {
				assert.Equal(t, tt.errors, fieldErrors(t, err))
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want.Total, out.Total)
			assert.Equal(t, tt.want.Page, out.Page)
			assert.Equal(t, tt.want.Size, out.Size)
			require.NotNil(t, out.Items, "items is an empty array, not null, when there are none")
			ids := make([]uint64, 0, len(out.Items))
			for _, it := range out.Items {
				ids = append(ids, it.ID)
			}
			assert.Equal(t, tt.ids, ids, "newest first")
		})
	}
}

// TestGet 检查单条查询和未找到时的错误。
func TestGet(t *testing.T) {
	svc := newService(biztest.NewRepo(seed...))

	out, err := svc.Get(t.Context(), 2)
	require.NoError(t, err)
	assert.Equal(t, uint64(2), out.ID)
	assert.Equal(t, "Second", out.Title)
	assert.Equal(t, "two", out.Body)
	assert.Equal(t, biz.StatusDraft, out.Status)
	assert.False(t, out.CreatedAt.IsZero())

	_, err = svc.Get(t.Context(), 99)
	assert.ErrorIs(t, err, biz.ErrNotFound)
}

// TestCreate 检查创建时的输入校验、默认状态和返回值。
func TestCreate(t *testing.T) {
	tests := []struct {
		name   string
		in     CreateInput
		status string              // 成功时新文章的状态
		errors []mvalid.FieldError // 不为空时要求校验失败
	}{
		{name: "default status", in: CreateInput{Title: "Hello", Body: "World"}, status: biz.StatusDraft},
		{name: "published", in: CreateInput{Title: "Hello", Status: biz.StatusPublished}, status: biz.StatusPublished},
		{
			name: "without title", in: CreateInput{Body: "World"},
			errors: []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title is required"}},
		},
		{
			name: "invalid fields", in: CreateInput{Title: strings.Repeat("标", 201), Status: "deleted"},
			errors: []mvalid.FieldError{
				{Field: "title", Rule: "max", Message: "title length must be at most 200"},
				{Field: "status", Rule: "oneof", Message: "status must be one of: draft, published"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			out, err := newService(repo).Create(t.Context(), tt.in)
			if tt.errors != nil {
				assert.Equal(t, tt.errors, fieldErrors(t, err))
				_, err := repo.Get(t.Context(), 4)
				assert.ErrorIs(t, err, biz.ErrNotFound, "nothing is saved")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, uint64(4), out.ID)
			assert.Equal(t, tt.in.Title, out.Title)
			assert.Equal(t, tt.status, out.Status)
			assert.False(t, out.CreatedAt.IsZero(), "the output is the saved article")
			saved, err := repo.Get(t.Context(), 4)
			require.NoError(t, err)
			assert.Equal(t, out, newOutput(saved))
		})
	}
}

// TestUpdate 检查整体替换、未找到和输入校验。
func TestUpdate(t *testing.T) {
	repo := biztest.NewRepo(seed...)
	svc := newService(repo)

	out, err := svc.Update(t.Context(), 1, UpdateInput{Title: "First v2", Body: "one v2"})
	require.NoError(t, err)
	assert.Equal(t, uint64(1), out.ID)
	assert.Equal(t, "First v2", out.Title)
	assert.Equal(t, biz.StatusDraft, out.Status, "status not given means draft")
	assert.False(t, out.CreatedAt.IsZero(), "the output is the whole article")
	saved, err := repo.Get(t.Context(), 1)
	require.NoError(t, err)
	assert.Equal(t, "one v2", saved.Body)

	_, err = svc.Update(t.Context(), 99, UpdateInput{Title: "x"})
	assert.ErrorIs(t, err, biz.ErrNotFound)

	_, err = svc.Update(t.Context(), 1, UpdateInput{})
	assert.Equal(t, []mvalid.FieldError{{Field: "title", Rule: "required", Message: "title is required"}}, fieldErrors(t, err))
}

// TestDelete 检查删除以及重复删除时的错误。
func TestDelete(t *testing.T) {
	repo := biztest.NewRepo(seed...)
	svc := newService(repo)

	require.NoError(t, svc.Delete(t.Context(), 3))
	_, err := repo.Get(t.Context(), 3)
	assert.ErrorIs(t, err, biz.ErrNotFound)

	assert.ErrorIs(t, svc.Delete(t.Context(), 3), biz.ErrNotFound)
}

// TestStorageError 检查 biz.ArticleRepo 返回的其他错误原样返回给入口。
func TestStorageError(t *testing.T) {
	tests := []struct {
		name string // 也是出错的操作名，见 biztest.Repo 的 FailOn
		call func(t *testing.T, svc *ArticleService) error
	}{
		{name: "list", call: func(t *testing.T, svc *ArticleService) error {
			_, err := svc.List(t.Context(), ListQuery{})
			return err
		}},
		{name: "get", call: func(t *testing.T, svc *ArticleService) error {
			_, err := svc.Get(t.Context(), 1)
			return err
		}},
		{name: "create", call: func(t *testing.T, svc *ArticleService) error {
			_, err := svc.Create(t.Context(), CreateInput{Title: "Hello"})
			return err
		}},
		{name: "update", call: func(t *testing.T, svc *ArticleService) error {
			_, err := svc.Update(t.Context(), 1, UpdateInput{Title: "First v2"})
			return err
		}},
		{name: "delete", call: func(t *testing.T, svc *ArticleService) error {
			return svc.Delete(t.Context(), 1)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := biztest.NewRepo(seed...)
			repo.FailOn = tt.name
			assert.ErrorIs(t, tt.call(t, newService(repo)), biztest.ErrStorage)
		})
	}
}
