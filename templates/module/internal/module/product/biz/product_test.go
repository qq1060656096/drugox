//drugox:file crud

package biz

import (
	"context"
	"errors"
	"strings"
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// recordRepo 是只记录调用的 ProductRepo：Save、Update 记下收到的记录，原样返回它和 err；List 记下页码和每页条数。
// usecase 的规则只关心传给 ProductRepo 的参数，实际存取行为由 data 包的测试覆盖。
type recordRepo struct {
	got   Product // Save、Update 收到的记录
	page  int     // List 收到的页码
	size  int     // List 收到的每页条数
	calls int     // Save、Update、List 被调用的次数
	err   error   // 每个方法返回的错误
	//drugox:if job
	before time.Time // PurgeInactive 收到的时间
	batch  int       // PurgeInactive 收到的每批条数
	//drugox:end
}

var _ ProductRepo = (*recordRepo)(nil)

func (r *recordRepo) Save(_ context.Context, p *Product) (*Product, error) {
	r.got = *p
	r.calls++
	return p, r.err
}

func (r *recordRepo) Update(_ context.Context, p *Product) (*Product, error) {
	r.got = *p
	r.calls++
	return p, r.err
}

func (r *recordRepo) FindByID(context.Context, uint64) (*Product, error) { return nil, r.err }

func (r *recordRepo) List(_ context.Context, page, size int) ([]*Product, int64, error) {
	r.page, r.size = page, size
	r.calls++
	return []*Product{{ID: 1, Name: "Pen"}}, 9, r.err
}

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

// fieldErrors 要求 err 是 *mvalid.Error，返回出错的字段名和规则。ctx 里没有翻译器，提示语是英文原文。
func fieldErrors(t *testing.T, err error) []string {
	t.Helper()
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve)
	var got []string
	for _, f := range ve.Fields {
		got = append(got, f.Field+":"+f.Rule)
	}
	return got
}

// TestNewProduct 检查工厂的去空白、默认状态和校验；造出的记录还没有 ID 和时间。
func TestNewProduct(t *testing.T) {
	got, err := NewProduct(t.Context(), CreateProductParams{Name: "  Pen  ", Description: " blue "})
	require.NoError(t, err)
	assert.Equal(t, &Product{Name: "Pen", Description: "blue", Status: StatusActive}, got,
		"trimmed, active by default, no ID or times yet")

	got, err = NewProduct(t.Context(), CreateProductParams{Name: "Pen", Status: StatusInactive})
	require.NoError(t, err)
	assert.Equal(t, StatusInactive, got.Status)

	for _, tt := range []struct {
		name string
		p    CreateProductParams
		want []string
	}{
		{"name missing", CreateProductParams{Name: "   "}, []string{"name:required"}},
		{"name too long", CreateProductParams{Name: strings.Repeat("x", 101)}, []string{"name:max"}},
		{"description too long", CreateProductParams{Name: "Pen", Description: strings.Repeat("x", 2001)}, []string{"description:max"}},
		{"bad status", CreateProductParams{Name: "Pen", Status: "gone"}, []string{"status:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewProduct(t.Context(), tt.p)
			assert.Equal(t, tt.want, fieldErrors(t, err))
			assert.Nil(t, got)
		})
	}
}

// TestUsecaseCreateProduct 检查新建时保存的是 NewProduct 造出的记录，参数不合法时不保存。
func TestUsecaseCreateProduct(t *testing.T) {
	repo := &recordRepo{}
	uc := NewProductUsecase(repo)
	got, err := uc.CreateProduct(t.Context(), CreateProductParams{Name: "  Pen  ", Description: " blue "})
	require.NoError(t, err)
	assert.Equal(t, Product{Name: "Pen", Description: "blue", Status: StatusActive}, repo.got)
	assert.Equal(t, repo.got, *got)

	_, err = uc.CreateProduct(t.Context(), CreateProductParams{Name: "   "})
	assert.Equal(t, []string{"name:required"}, fieldErrors(t, err))
	assert.Equal(t, 1, repo.calls, "invalid params are not saved")
}

// TestUsecaseUpdateProduct 检查修改时的去空白和校验，参数不合法时不写库。
func TestUsecaseUpdateProduct(t *testing.T) {
	repo := &recordRepo{}
	uc := NewProductUsecase(repo)
	_, err := uc.UpdateProduct(t.Context(), UpdateProductParams{ID: 1, Name: " Renamed ", Description: " new ", Status: StatusInactive})
	require.NoError(t, err)
	assert.Equal(t, Product{ID: 1, Name: "Renamed", Description: "new", Status: StatusInactive}, repo.got)

	for _, tt := range []struct {
		name string
		p    UpdateProductParams
		want []string
	}{
		{"name missing", UpdateProductParams{ID: 1}, []string{"name:required"}},
		{"name too long", UpdateProductParams{ID: 1, Name: strings.Repeat("x", 101)}, []string{"name:max"}},
		{"bad status", UpdateProductParams{ID: 1, Name: "Pen", Status: "gone"}, []string{"status:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdateProduct(t.Context(), tt.p)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}
	assert.Equal(t, 1, repo.calls, "invalid params are not written")
}

// TestUsecaseDefaultStatus 检查新建和修改时的默认状态。
func TestUsecaseDefaultStatus(t *testing.T) {
	for _, tt := range []struct{ status, want string }{
		{"", StatusActive},
		{StatusActive, StatusActive},
		{StatusInactive, StatusInactive},
	} {
		t.Run("create "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			got, err := NewProductUsecase(repo).CreateProduct(t.Context(), CreateProductParams{Name: "Pen", Status: tt.status})
			require.NoError(t, err)
			assert.Equal(t, tt.want, got.Status)
			assert.Equal(t, tt.want, repo.got.Status)
		})
		t.Run("update "+tt.want, func(t *testing.T) {
			repo := &recordRepo{}
			_, err := NewProductUsecase(repo).UpdateProduct(t.Context(), UpdateProductParams{ID: 1, Name: "Pen", Status: tt.status})
			require.NoError(t, err)
			assert.Equal(t, Product{ID: 1, Name: "Pen", Status: tt.want}, repo.got)
		})
	}
}

// TestUsecaseListProduct 检查分页的默认值和校验：返回的页码、每页条数是填了默认值之后的。
func TestUsecaseListProduct(t *testing.T) {
	repo := &recordRepo{}
	uc := NewProductUsecase(repo)
	page, err := uc.ListProduct(t.Context(), ListProductParams{})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 20}, []int{repo.page, repo.size}, "defaults reach the repo")
	assert.Equal(t, []int{1, 20}, []int{page.Page, page.Size})
	assert.EqualValues(t, 9, page.Total)
	require.Len(t, page.Items, 1)

	page, err = uc.ListProduct(t.Context(), ListProductParams{Page: 3, Size: 5})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 5}, []int{repo.page, repo.size})
	assert.Equal(t, []int{3, 5}, []int{page.Page, page.Size})

	_, err = uc.ListProduct(t.Context(), ListProductParams{Page: -1, Size: 101})
	assert.Equal(t, []string{"page:min", "size:max"}, fieldErrors(t, err))
	_, err = uc.ListProduct(t.Context(), ListProductParams{Page: 461168601842738793, Size: 20})
	assert.Equal(t, []string{"page:max"}, fieldErrors(t, err), "a page whose offset would overflow is rejected")
	assert.Equal(t, 2, repo.calls, "invalid params do not reach the repo")
}

// TestUsecaseReturnsRepoErrors 检查业务层保留仓储返回的错误。
func TestUsecaseReturnsRepoErrors(t *testing.T) {
	errDB := errors.New("db down")
	uc := NewProductUsecase(&recordRepo{err: errDB})
	ctx := t.Context()
	_, err := uc.CreateProduct(ctx, CreateProductParams{Name: "Pen"})
	assert.ErrorIs(t, err, errDB, "create")
	_, err = uc.UpdateProduct(ctx, UpdateProductParams{ID: 1, Name: "Pen"})
	assert.ErrorIs(t, err, errDB, "update")
	assert.ErrorIs(t, uc.DeleteProduct(ctx, 1), errDB, "delete")
	_, err = uc.GetProduct(ctx, 1)
	assert.ErrorIs(t, err, errDB, "get")
	_, err = uc.ListProduct(ctx, ListProductParams{})
	assert.ErrorIs(t, err, errDB, "list")
	//drugox:if job
	_, err = uc.PurgeInactiveProducts(ctx, time.Now())
	assert.ErrorIs(t, err, errDB, "purge inactive")
	//drugox:end
}
