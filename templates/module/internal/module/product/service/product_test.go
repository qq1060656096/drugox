//drugox:file crud

package service

import (
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz/biztest"
)

// newService 用 repo 组装 usecase 和 ProductService，repo 里先放三条记录：ID 1、2、3。
func newService(t *testing.T) (*ProductService, *biztest.Repo) {
	t.Helper()
	repo := biztest.NewRepo(biz.Product{Name: "First"}, biz.Product{Name: "Second"}, biz.Product{Name: "Third"})
	return NewProductService(biz.NewProductUsecase(repo)), repo
}

// TestListProduct 检查列表的输出：biz 填的默认页码和每页条数、倒序、没有记录时是空数组。校验的用例在 biz 的测试里。
func TestListProduct(t *testing.T) {
	svc, _ := newService(t)
	out, err := svc.ListProduct(t.Context(), &ListProductInput{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), out.Total)
	assert.Equal(t, []int{1, 20}, []int{out.Page, out.Size})
	require.Len(t, out.Items, 3)
	assert.Equal(t, uint64(3), out.Items[0].ID, "newest first")

	out, err = svc.ListProduct(t.Context(), &ListProductInput{Page: 9})
	require.NoError(t, err)
	require.NotNil(t, out.Items, "items is an empty array, not null, when there are none")
	assert.Empty(t, out.Items)

	_, err = svc.ListProduct(t.Context(), &ListProductInput{Size: 101})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
}

// TestCreateProduct 检查新建：输入转成参数交给 biz，输出是保存后的整条记录。校验的用例在 biz 的测试里。
func TestCreateProduct(t *testing.T) {
	svc, _ := newService(t)
	in := &CreateProductInput{Name: "  Pen  ", Description: " blue "}
	out, err := svc.CreateProduct(t.Context(), in)
	require.NoError(t, err)
	assert.Equal(t, "Pen", out.Name)
	assert.Equal(t, "blue", out.Description)
	assert.Equal(t, biz.StatusActive, out.Status)
	assert.Equal(t, uint64(4), out.ID)
	assert.False(t, out.CreatedAt.IsZero())
	assert.Equal(t, "  Pen  ", in.Name, "the caller's input is not changed")

	_, err = svc.CreateProduct(t.Context(), &CreateProductInput{Name: "   "})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")
	require.Len(t, ve.Fields, 1)
	assert.Equal(t, "name", ve.Fields[0].Field, "the field is named as in the input's json tag")
}

// TestUpdateGetDeleteProduct 检查修改、读取和删除，以及记录不存在时的错误。
func TestUpdateGetDeleteProduct(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	updated, err := svc.UpdateProduct(ctx, &UpdateProductInput{ID: 1, Name: "Renamed", Status: biz.StatusInactive})
	require.NoError(t, err)
	assert.Equal(t, "Renamed", updated.Name)
	got, err := svc.GetProduct(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, biz.StatusInactive, got.Status)

	_, err = svc.UpdateProduct(ctx, &UpdateProductInput{ID: 99, Name: "x"})
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = svc.UpdateProduct(ctx, &UpdateProductInput{ID: 1})
	var ve *mvalid.Error
	require.ErrorAs(t, err, &ve, "the validation error from biz is returned as is")

	require.NoError(t, svc.DeleteProduct(ctx, 1))
	_, err = svc.GetProduct(ctx, 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, svc.DeleteProduct(ctx, 1), biz.ErrNotFound)
}

// TestStorageErrors 检查数据库故障原样返回。
func TestStorageErrors(t *testing.T) {
	svc, repo := newService(t)
	ctx := t.Context()
	for _, op := range []string{"save", "update", "delete", "find", "list"} {
		repo.FailOn = op
		var err error
		switch op {
		case "save":
			_, err = svc.CreateProduct(ctx, &CreateProductInput{Name: "x"})
		case "update":
			_, err = svc.UpdateProduct(ctx, &UpdateProductInput{ID: 1, Name: "x"})
		case "delete":
			err = svc.DeleteProduct(ctx, 1)
		case "find":
			_, err = svc.GetProduct(ctx, 1)
		case "list":
			_, err = svc.ListProduct(ctx, &ListProductInput{})
		}
		assert.ErrorIs(t, err, biztest.ErrStorage, op)
	}
}

//drugox:if job

// TestPurgeInactiveProducts 检查清理停用超过 30 天的记录。
func TestPurgeInactiveProducts(t *testing.T) {
	svc, repo := newService(t)
	ctx := t.Context()
	_, err := svc.UpdateProduct(ctx, &UpdateProductInput{ID: 1, Name: "First", Status: biz.StatusInactive})
	require.NoError(t, err)
	repo.SetUpdatedAt(1, time.Now().Add(-31*24*time.Hour))
	_, err = svc.UpdateProduct(ctx, &UpdateProductInput{ID: 2, Name: "Second", Status: biz.StatusInactive})
	require.NoError(t, err)

	out, err := svc.PurgeInactiveProducts(ctx)
	require.NoError(t, err)
	assert.EqualValues(t, 1, out.Deleted, "only the record inactive for more than 30 days")
	_, err = svc.GetProduct(ctx, 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
}

//drugox:end
