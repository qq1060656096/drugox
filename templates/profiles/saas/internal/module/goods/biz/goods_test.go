package biz

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"
)

// recordRepo 是只记录调用的 GoodsRepo：Save、Update 记下收到的商品，原样返回它和 err；List 记下页码和每页条数。
// usecase 的规则只关心传给 GoodsRepo 的参数，实际存取行为由 data 包的测试覆盖。
type recordRepo struct {
	got   Goods // Save、Update 收到的商品
	page  int   // List 收到的页码
	size  int   // List 收到的每页条数
	calls int   // Save、Update、List 被调用的次数
	err   error // 每个方法返回的错误
}

var _ GoodsRepo = (*recordRepo)(nil)

func (r *recordRepo) Save(_ context.Context, g *Goods) (*Goods, error) {
	r.got = *g
	r.calls++
	return g, r.err
}

func (r *recordRepo) Update(_ context.Context, g *Goods) (*Goods, error) {
	r.got = *g
	r.calls++
	return g, r.err
}

func (r *recordRepo) FindByID(context.Context, uint64) (*Goods, error) { return nil, r.err }

func (r *recordRepo) List(_ context.Context, page, size int) ([]*Goods, int64, error) {
	r.page, r.size = page, size
	r.calls++
	return []*Goods{{ID: 1, Name: "Pen"}}, 9, r.err
}

func (r *recordRepo) Delete(context.Context, uint64) error { return r.err }

// clockAt 是东八区的一个带纳秒的时刻，wantNow 是业务规则该用的时间：换成 UTC、截到微秒。
var (
	clockAt = time.Date(2026, 12, 24, 11, 0, 0, 123456789, time.FixedZone("UTC+8", 8*60*60))
	wantNow = time.Date(2026, 12, 24, 3, 0, 0, 123456000, time.UTC)
)

// newUsecase 返回时钟停在 clockAt 的 GoodsUsecase。
func newUsecase(repo GoodsRepo) *GoodsUsecase {
	return NewGoodsUsecase(repo, WithClock(func() time.Time { return clockAt }))
}

// fieldErrors 要求 err 是 *mvalid.Error，返回出错的字段名和规则。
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

// invalid 是新建和修改共用的校验用例。
var invalid = []struct {
	name   string
	goods  string
	price  *int64
	status int
	want   []string
}{
	{"name missing", "", new(int64(1)), 0, []string{"name:required"}},
	{"name blank", " \t ", new(int64(1)), 0, []string{"name:required"}},
	{"name too long", strings.Repeat("笔", 129), new(int64(1)), 0, []string{"name:max"}},
	{"price missing", "Pen", nil, 0, []string{"price:required"}},
	{"price negative", "Pen", new(int64(-1)), 0, []string{"price:min"}},
	{"status unknown", "Pen", new(int64(1)), 3, []string{"status:oneof"}},
	{"status negative", "Pen", new(int64(1)), -1, []string{"status:oneof"}},
	{"several fields", "", new(int64(-1)), 3, []string{"name:required", "price:min", "status:oneof"}},
}

// TestNewGoods 检查工厂的去空白、默认状态和校验的边界；造出的商品还没有 ID。
func TestNewGoods(t *testing.T) {
	got, err := NewGoods(t.Context(), CreateGoodsParams{Name: "  Pen  ", Price: new(int64(150))}, wantNow)
	require.NoError(t, err)
	assert.Equal(t, &Goods{Name: "Pen", Price: 150, Status: StatusOnSale, CreatedAt: wantNow, UpdatedAt: wantNow}, got,
		"trimmed, on sale by default, no ID yet")

	got, err = NewGoods(t.Context(), CreateGoodsParams{Name: " " + strings.Repeat("笔", 128) + " ", Price: new(int64(0)), Status: StatusOffSale}, wantNow)
	require.NoError(t, err, "the length is counted in characters after trimming, and a price of 0 is allowed")
	assert.Equal(t, strings.Repeat("笔", 128), got.Name)
	assert.Zero(t, got.Price)
	assert.Equal(t, StatusOffSale, got.Status)

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewGoods(t.Context(), CreateGoodsParams{Name: tt.goods, Price: tt.price, Status: tt.status}, wantNow)
			assert.Equal(t, tt.want, fieldErrors(t, err))
			assert.Nil(t, got)
		})
	}
}

// TestUsecaseCreateGoods 检查新建时保存的是 NewGoods 造出的商品，时间来自时钟；参数不合法时不保存。
func TestUsecaseCreateGoods(t *testing.T) {
	repo := &recordRepo{}
	uc := newUsecase(repo)
	got, err := uc.CreateGoods(t.Context(), CreateGoodsParams{Name: "  Pen  ", Price: new(int64(150))})
	require.NoError(t, err)
	assert.Equal(t, Goods{Name: "Pen", Price: 150, Status: StatusOnSale, CreatedAt: wantNow, UpdatedAt: wantNow}, repo.got)
	assert.Equal(t, repo.got, *got)

	_, err = uc.CreateGoods(t.Context(), CreateGoodsParams{Name: "   ", Price: new(int64(150))})
	assert.Equal(t, []string{"name:required"}, fieldErrors(t, err))
	assert.Equal(t, 1, repo.calls, "invalid params are not saved")
}

// TestUsecaseUpdateGoods 检查修改时的去空白、默认状态、时间和校验，参数不合法时不写库。
func TestUsecaseUpdateGoods(t *testing.T) {
	repo := &recordRepo{}
	uc := newUsecase(repo)
	_, err := uc.UpdateGoods(t.Context(), UpdateGoodsParams{ID: 1, Name: " Pencil ", Price: new(int64(80)), Status: StatusOffSale})
	require.NoError(t, err)
	assert.Equal(t, Goods{ID: 1, Name: "Pencil", Price: 80, Status: StatusOffSale, UpdatedAt: wantNow}, repo.got)

	_, err = uc.UpdateGoods(t.Context(), UpdateGoodsParams{ID: 1, Name: "Pencil", Price: new(int64(0))})
	require.NoError(t, err, "a price of 0 is allowed")
	assert.Zero(t, repo.got.Price)
	assert.Equal(t, StatusOnSale, repo.got.Status, "on sale by default")

	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := uc.UpdateGoods(t.Context(), UpdateGoodsParams{ID: 1, Name: tt.goods, Price: tt.price, Status: tt.status})
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}
	assert.Equal(t, 2, repo.calls, "invalid params are not written")
}

// TestUsecaseListGoods 检查分页的默认值和校验：返回的页码、每页条数是填了默认值之后的。
func TestUsecaseListGoods(t *testing.T) {
	repo := &recordRepo{}
	uc := newUsecase(repo)
	page, err := uc.ListGoods(t.Context(), ListGoodsParams{})
	require.NoError(t, err)
	assert.Equal(t, []int{1, 20}, []int{repo.page, repo.size}, "defaults reach the repo")
	assert.Equal(t, []int{1, 20}, []int{page.Page, page.Size})
	assert.EqualValues(t, 9, page.Total)
	require.Len(t, page.Items, 1)

	page, err = uc.ListGoods(t.Context(), ListGoodsParams{Page: 3, Size: 100})
	require.NoError(t, err)
	assert.Equal(t, []int{3, 100}, []int{repo.page, repo.size})
	assert.Equal(t, []int{3, 100}, []int{page.Page, page.Size})

	_, err = uc.ListGoods(t.Context(), ListGoodsParams{Page: -1, Size: 101})
	assert.Equal(t, []string{"page:min", "size:max"}, fieldErrors(t, err))
	_, err = uc.ListGoods(t.Context(), ListGoodsParams{Page: 1000001})
	assert.Equal(t, []string{"page:max"}, fieldErrors(t, err), "a page whose offset could overflow is rejected")
	assert.Equal(t, 2, repo.calls, "invalid params do not reach the repo")
}

// TestUsecaseReturnsRepoErrors 检查业务层保留仓储返回的错误。
func TestUsecaseReturnsRepoErrors(t *testing.T) {
	errDB := errors.New("db down")
	uc := NewGoodsUsecase(&recordRepo{err: errDB})
	ctx := t.Context()
	_, err := uc.CreateGoods(ctx, CreateGoodsParams{Name: "Pen", Price: new(int64(150))})
	assert.ErrorIs(t, err, errDB, "create")
	_, err = uc.UpdateGoods(ctx, UpdateGoodsParams{ID: 1, Name: "Pen", Price: new(int64(150))})
	assert.ErrorIs(t, err, errDB, "update")
	assert.ErrorIs(t, uc.DeleteGoods(ctx, 1), errDB, "delete")
	_, err = uc.GetGoods(ctx, 1)
	assert.ErrorIs(t, err, errDB, "get")
	_, err = uc.ListGoods(ctx, ListGoodsParams{})
	assert.ErrorIs(t, err, errDB, "list")
}
