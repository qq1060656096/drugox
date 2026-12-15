package biz

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordRepo 是只记录调用的 ProductRepo：Create、Update 记下收到的记录，返回 err。
// usecase 的规则只关心传给 ProductRepo 的参数，实际存取行为由 data 包的测试覆盖。
type recordRepo struct {
	got Product // Create、Update 收到的记录
	err error   // 每个方法返回的错误
}

var _ ProductRepo = (*recordRepo)(nil)

func (r *recordRepo) List(context.Context, int, int) ([]Product, int64, error) { return nil, 0, r.err }

func (r *recordRepo) Get(context.Context, uint64) (Product, error) { return Product{}, r.err }

func (r *recordRepo) Create(_ context.Context, p *Product) error {
	r.got = *p
	return r.err
}

func (r *recordRepo) Update(_ context.Context, p *Product) error {
	r.got = *p
	return r.err
}

func (r *recordRepo) Delete(context.Context, uint64) error { return r.err }

// TestUsecaseDefaultStatus 检查新建和修改时的默认状态。
func TestUsecaseDefaultStatus(t *testing.T) {
	for _, tt := range []struct{ status, want string }{
		{"", StatusActive},
		{StatusActive, StatusActive},
		{StatusInactive, StatusInactive},
	} {
		t.Run("create "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			p := Product{Name: "Pen", Status: tt.status}
			require.NoError(t, NewProductUsecase(repo).Create(t.Context(), &p))
			assert.Equal(t, tt.want, repo.got.Status)
		})
		t.Run("update "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			p := Product{ID: 1, Name: "Pen", Status: tt.status}
			require.NoError(t, NewProductUsecase(repo).Update(t.Context(), &p))
			assert.Equal(t, Product{ID: 1, Name: "Pen", Status: tt.want}, repo.got)
		})
	}
}

// TestUsecaseReturnsRepoErrors 检查业务层保留仓储返回的错误。
func TestUsecaseReturnsRepoErrors(t *testing.T) {
	errDB := errors.New("db down")
	uc := NewProductUsecase(&recordRepo{err: errDB})
	ctx := t.Context()
	_, _, err := uc.List(ctx, 1, 20)
	assert.ErrorIs(t, err, errDB, "list")
	_, err = uc.Get(ctx, 1)
	assert.ErrorIs(t, err, errDB, "get")
	assert.ErrorIs(t, uc.Create(ctx, &Product{}), errDB, "create")
	assert.ErrorIs(t, uc.Update(ctx, &Product{ID: 1}), errDB, "update")
	assert.ErrorIs(t, uc.Delete(ctx, 1), errDB, "delete")
}
