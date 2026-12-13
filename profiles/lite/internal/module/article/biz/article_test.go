package biz

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordRepo 是只记录调用的 ArticleRepo：Create、Update 记下收到的文章，返回 err。
// usecase 的规则只关心传给 ArticleRepo 的参数，实际存取行为由 data 包的 SQLite 单测覆盖。
type recordRepo struct {
	got Article // Create、Update 收到的文章
	err error   // 每个方法返回的错误
}

var _ ArticleRepo = (*recordRepo)(nil)

func (r *recordRepo) List(context.Context, int, int) ([]Article, int64, error) { return nil, 0, r.err }

func (r *recordRepo) Get(context.Context, uint64) (Article, error) { return Article{}, r.err }

func (r *recordRepo) Create(_ context.Context, a *Article) error {
	r.got = *a
	return r.err
}

func (r *recordRepo) Update(_ context.Context, a *Article) error {
	r.got = *a
	return r.err
}

func (r *recordRepo) Delete(context.Context, uint64) error { return r.err }

// TestArticleUsecaseDefaultStatus 检查创建和修改时的默认状态。
func TestArticleUsecaseDefaultStatus(t *testing.T) {
	tests := []struct {
		name   string
		status string
		want   string
	}{
		{name: "status not given", status: "", want: StatusDraft},
		{name: "draft", status: StatusDraft, want: StatusDraft},
		{name: "published", status: StatusPublished, want: StatusPublished},
	}
	for _, tt := range tests {
		t.Run("create "+tt.name, func(t *testing.T) {
			repo := &recordRepo{}
			a := Article{Title: "Hello", Status: tt.status}
			require.NoError(t, NewArticleUsecase(repo).Create(t.Context(), &a))
			assert.Equal(t, tt.want, repo.got.Status)
			assert.Equal(t, tt.want, a.Status)
		})
		t.Run("update "+tt.name, func(t *testing.T) {
			repo := &recordRepo{}
			a := Article{ID: 1, Title: "Hello", Status: tt.status}
			require.NoError(t, NewArticleUsecase(repo).Update(t.Context(), &a))
			assert.Equal(t, Article{ID: 1, Title: "Hello", Status: tt.want}, repo.got)
		})
	}
}

// TestArticleUsecaseReturnsRepoErrors 检查业务层保留仓储返回的错误。
func TestArticleUsecaseReturnsRepoErrors(t *testing.T) {
	errDB := errors.New("db down")
	uc := NewArticleUsecase(&recordRepo{err: errDB})
	ctx := t.Context()

	_, _, err := uc.List(ctx, 1, 20)
	assert.ErrorIs(t, err, errDB, "list")
	_, err = uc.Get(ctx, 1)
	assert.ErrorIs(t, err, errDB, "get")
	assert.ErrorIs(t, uc.Create(ctx, &Article{}), errDB, "create")
	assert.ErrorIs(t, uc.Update(ctx, &Article{ID: 1}), errDB, "update")
	assert.ErrorIs(t, uc.Delete(ctx, 1), errDB, "delete")
}
