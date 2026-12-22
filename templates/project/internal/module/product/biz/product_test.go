//drugox:file crud

package biz

import (
	"context"
	"errors"
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// recordRepo 是只记录调用的 ProductRepo：Save、Update 记下收到的记录，原样返回它和 err。
// usecase 的规则只关心传给 ProductRepo 的参数，实际存取行为由 data 包的测试覆盖。
type recordRepo struct {
	got Product // Save、Update 收到的记录
	err error   // 每个方法返回的错误
	//drugox:if job
	before time.Time // PurgeInactive 收到的时间
	batch  int       // PurgeInactive 收到的每批条数
	//drugox:end
}

var _ ProductRepo = (*recordRepo)(nil)

func (r *recordRepo) Save(_ context.Context, p *Product) (*Product, error) {
	r.got = *p
	return p, r.err
}

func (r *recordRepo) Update(_ context.Context, p *Product) (*Product, error) {
	r.got = *p
	return p, r.err
}

func (r *recordRepo) FindByID(context.Context, uint64) (*Product, error) { return nil, r.err }

func (r *recordRepo) List(context.Context, int, int) ([]*Product, int64, error) { return nil, 0, r.err }

func (r *recordRepo) Delete(context.Context, uint64) error { return r.err }

//drugox:if job

func (r *recordRepo) PurgeInactive(_ context.Context, before time.Time, batch int) (int64, error) {
	r.before, r.batch = before, batch
	return 3, r.err
}

// TestUsecasePurgeInactiveProducts 检查清理的是停用超过 InactiveRetention 的记录，每批 PurgeBatch 条。
func TestUsecasePurgeInactiveProducts(t *testing.T) {
	repo := &recordRepo{}
	now := time.Date(2026, 12, 16, 3, 0, 0, 0, time.UTC)
	n, err := NewProductUsecase(repo).PurgeInactiveProducts(t.Context(), now)
	require.NoError(t, err)
	assert.EqualValues(t, 3, n)
	assert.Equal(t, now.Add(-30*24*time.Hour), repo.before)
	assert.Equal(t, PurgeBatch, repo.batch)
}

//drugox:end

// TestUsecaseDefaultStatus 检查新建和修改时的默认状态，且不修改调用方传入的记录。
func TestUsecaseDefaultStatus(t *testing.T) {
	for _, tt := range []struct{ status, want string }{
		{"", StatusActive},
		{StatusActive, StatusActive},
		{StatusInactive, StatusInactive},
	} {
		t.Run("create "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			p := Product{Name: "Pen", Status: tt.status}
			got, err := NewProductUsecase(repo).CreateProduct(t.Context(), &p)
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Status)
			assert.Equal(t, tt.want, repo.got.Status)
			assert.Equal(t, tt.status, p.Status, "the caller's record is not changed")
		})
		t.Run("update "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			p := Product{ID: 1, Name: "Pen", Status: tt.status}
			_, err := NewProductUsecase(repo).UpdateProduct(t.Context(), &p)
			require.NoError(t, err)
			assert.Equal(t, Product{ID: 1, Name: "Pen", Status: tt.want}, repo.got)
		})
	}
}

// TestUsecaseReturnsRepoErrors 检查业务层保留仓储返回的错误。
func TestUsecaseReturnsRepoErrors(t *testing.T) {
	errDB := errors.New("db down")
	uc := NewProductUsecase(&recordRepo{err: errDB})
	ctx := t.Context()
	_, err := uc.CreateProduct(ctx, &Product{})
	assert.ErrorIs(t, err, errDB, "create")
	_, err = uc.UpdateProduct(ctx, &Product{ID: 1})
	assert.ErrorIs(t, err, errDB, "update")
	assert.ErrorIs(t, uc.DeleteProduct(ctx, 1), errDB, "delete")
	_, err = uc.GetProduct(ctx, 1)
	assert.ErrorIs(t, err, errDB, "get")
	_, _, err = uc.ListProduct(ctx, 1, 20)
	assert.ErrorIs(t, err, errDB, "list")
	//drugox:if job
	_, err = uc.PurgeInactiveProducts(ctx, time.Now())
	assert.ErrorIs(t, err, errDB, "purge inactive")
	//drugox:end
}
