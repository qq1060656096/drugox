package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb/idbtest"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz/biztest"
)

// newService 用内存仓储组装 usecase 和 GoodsService，仓储里先放三个商品：ID 1、2、3。
func newService(t *testing.T) (*GoodsService, *biztest.Repo) {
	t.Helper()
	repo := biztest.NewRepo(biz.Goods{Name: "First"}, biz.Goods{Name: "Second"}, biz.Goods{Name: "Third"})
	return NewGoodsService(biz.NewGoodsUsecase(repo)), repo
}

// TestListGoods 检查列表的输出：biz 填的默认页码和每页条数、倒序、没有商品时是空数组。校验的用例在 biz 的测试里。
func TestListGoods(t *testing.T) {
	svc, _ := newService(t)
	out, err := svc.ListGoods(idbtest.MemoryBusiness(t, t.Context()), &ListGoodsInput{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), out.Total)
	assert.Equal(t, []int{1, 20}, []int{out.Page, out.Size})
	require.Len(t, out.Items, 3)
	assert.Equal(t, uint64(3), out.Items[0].ID, "newest first")

	out, err = svc.ListGoods(idbtest.MemoryBusiness(t, t.Context()), &ListGoodsInput{Page: 9})
	require.NoError(t, err)
	require.NotNil(t, out.Items, "items is an empty array, not null, when there are none")
	assert.Empty(t, out.Items)

	_, err = svc.ListGoods(idbtest.MemoryBusiness(t, t.Context()), &ListGoodsInput{Size: 101})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
}

// TestCreateGoods 检查新建：输入转成参数交给 biz，输出是保存后的整个商品。校验的用例在 biz 的测试里。
func TestCreateGoods(t *testing.T) {
	svc, _ := newService(t)
	in := &CreateGoodsInput{Name: "  Pen  ", Price: new(int64(150)), Status: biz.StatusOffSale}
	out, err := svc.CreateGoods(idbtest.MemoryBusiness(t, t.Context()), in)
	require.NoError(t, err)
	assert.Equal(t, uint64(4), out.ID)
	assert.Equal(t, "Pen", out.Name)
	assert.EqualValues(t, 150, out.Price)
	assert.Equal(t, biz.StatusOffSale, out.Status)
	assert.False(t, out.CreatedAt.IsZero())
	assert.Equal(t, out.CreatedAt, out.UpdatedAt)
	assert.Equal(t, "  Pen  ", in.Name, "the caller's input is not changed")

	_, err = svc.CreateGoods(idbtest.MemoryBusiness(t, t.Context()), &CreateGoodsInput{Name: "   ", Price: new(int64(150))})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
	require.Len(t, ve.Fields, 1)
	assert.Equal(t, "name", ve.Fields[0].Field, "the field is named as in the input's json tag")
}

// TestUpdateGetDeleteGoods 检查修改、读取和删除，以及商品不存在时的错误。
func TestUpdateGetDeleteGoods(t *testing.T) {
	svc, _ := newService(t)
	ctx := idbtest.MemoryBusiness(t, t.Context())
	updated, err := svc.UpdateGoods(ctx, &UpdateGoodsInput{ID: 1, Name: "Renamed", Price: new(int64(80)), Status: biz.StatusOffSale})
	require.NoError(t, err)
	assert.Equal(t, "Renamed", updated.Name)
	assert.EqualValues(t, 80, updated.Price)
	got, err := svc.GetGoods(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, updated, got)

	_, err = svc.UpdateGoods(ctx, &UpdateGoodsInput{ID: 99, Name: "x", Price: new(int64(80))})
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = svc.UpdateGoods(ctx, &UpdateGoodsInput{ID: 1, Name: "Renamed"})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
	require.Len(t, ve.Fields, 1)
	assert.Equal(t, "price", ve.Fields[0].Field)
	got, err = svc.GetGoods(ctx, 1)
	require.NoError(t, err)
	assert.EqualValues(t, 80, got.Price, "a missing price does not reset it to 0")

	require.NoError(t, svc.DeleteGoods(ctx, 1))
	_, err = svc.GetGoods(ctx, 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, svc.DeleteGoods(ctx, 1), biz.ErrNotFound)
}

// cancelUpdateRepo 模拟更新已拿到结果，但请求在事务提交前被取消。
type cancelUpdateRepo struct {
	biz.GoodsRepo
	cancel context.CancelFunc
}

func (r cancelUpdateRepo) Update(_ context.Context, g *biz.Goods) (*biz.Goods, error) {
	r.cancel()
	return g, nil
}

// TestUpdateGoodsCommitFailure 检查提交失败时不会把回调里的商品返回给调用方。
func TestUpdateGoodsCommitFailure(t *testing.T) {
	dbs := idbtest.Open(t)
	idbtest.Seed(t, dbs)
	ctx, cancel := context.WithCancel(idb.Public.WithDB(idbtest.Context(t, 1), dbs.MustDefault().DB()))
	defer cancel()
	ctx, err := idb.WithBusiness(ctx, dbs, idb.BusinessConfig{})
	require.NoError(t, err)
	svc := NewGoodsService(biz.NewGoodsUsecase(cancelUpdateRepo{cancel: cancel}))

	out, err := svc.UpdateGoods(ctx, &UpdateGoodsInput{ID: 1, Name: "Ink", Price: new(int64(80))})
	require.ErrorIs(t, ctx.Err(), context.Canceled)
	require.Error(t, err)
	assert.Nil(t, out)
}

// TestStorageErrors 检查数据库故障原样返回。
func TestStorageErrors(t *testing.T) {
	svc, repo := newService(t)
	ctx := idbtest.MemoryBusiness(t, t.Context())
	for _, op := range []string{"save", "update", "delete", "find", "list"} {
		repo.FailOn = op
		var err error
		switch op {
		case "save":
			_, err = svc.CreateGoods(ctx, &CreateGoodsInput{Name: "x", Price: new(int64(80))})
		case "update":
			_, err = svc.UpdateGoods(ctx, &UpdateGoodsInput{ID: 1, Name: "x", Price: new(int64(80))})
		case "delete":
			err = svc.DeleteGoods(ctx, 1)
		case "find":
			_, err = svc.GetGoods(ctx, 1)
		case "list":
			_, err = svc.ListGoods(ctx, &ListGoodsInput{})
		}
		assert.ErrorIs(t, err, biztest.ErrStorage, op)
	}
}
