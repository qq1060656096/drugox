//drugox:file crud

package service

import (
	"strings"
	"testing"
	//drugox:if job
	"time"
	//drugox:end

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz/biztest"
)

// newService 用 repo 组装 usecase 和 ProductService，repo 里先放三条记录：ID 1、2、3。
func newService(t *testing.T) (*ProductService, *biztest.Repo) {
	t.Helper()
	repo := biztest.NewRepo(biz.Product{Name: "First"}, biz.Product{Name: "Second"}, biz.Product{Name: "Third"})
	return NewProductService(biz.NewProductUsecase(repo)), repo
}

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

// TestListProduct 检查分页默认值、倒序和请求校验。
func TestListProduct(t *testing.T) {
	svc, _ := newService(t)
	reply, err := svc.ListProduct(t.Context(), &ListProductRequest{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), reply.Total)
	assert.Equal(t, []int{1, 20}, []int{reply.Page, reply.Size})
	require.Len(t, reply.Items, 3)
	assert.Equal(t, uint64(3), reply.Items[0].ID, "newest first")

	reply, err = svc.ListProduct(t.Context(), &ListProductRequest{Page: 9})
	require.NoError(t, err)
	require.NotNil(t, reply.Items, "items is an empty array, not null, when there are none")
	assert.Empty(t, reply.Items)

	_, err = svc.ListProduct(t.Context(), &ListProductRequest{Page: -1, Size: 101})
	assert.Equal(t, []string{"page:min", "size:max"}, fieldErrors(t, err))
	_, err = svc.ListProduct(t.Context(), &ListProductRequest{Page: 461168601842738793, Size: 20})
	assert.Equal(t, []string{"page:max"}, fieldErrors(t, err), "a page whose offset would overflow is rejected")
}

// TestCreateProduct 检查新建时的去空白、默认状态和请求校验。
func TestCreateProduct(t *testing.T) {
	svc, _ := newService(t)
	req := &CreateProductRequest{Name: "  Pen  ", Description: " blue "}
	reply, err := svc.CreateProduct(t.Context(), req)
	require.NoError(t, err)
	// 字段经 reply.Product 读：模块名和字段同名时（如 status），reply.Status 是嵌入的整条记录，不是状态
	got := reply.Product
	assert.Equal(t, "Pen", got.Name)
	assert.Equal(t, "blue", got.Description)
	assert.Equal(t, biz.StatusActive, got.Status)
	assert.Equal(t, uint64(4), reply.ID)
	assert.Equal(t, "  Pen  ", req.Name, "the caller's request is not changed")

	for _, tt := range []struct {
		name string
		req  *CreateProductRequest
		want []string
	}{
		{"name missing", &CreateProductRequest{Name: "   "}, []string{"name:required"}},
		{"name too long", &CreateProductRequest{Name: strings.Repeat("x", 101)}, []string{"name:max"}},
		{"bad status", &CreateProductRequest{Name: "Pen", Status: "gone"}, []string{"status:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.CreateProduct(t.Context(), tt.req)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}
}

// TestUpdateGetDeleteProduct 检查修改、读取和删除，以及记录不存在时的错误。
func TestUpdateGetDeleteProduct(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	updated, err := svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 1, Name: "Renamed", Status: biz.StatusInactive})
	require.NoError(t, err)
	p := updated.Product
	assert.Equal(t, "Renamed", p.Name)
	got, err := svc.GetProduct(ctx, &GetProductRequest{ID: 1})
	require.NoError(t, err)
	p = got.Product
	assert.Equal(t, biz.StatusInactive, p.Status)

	_, err = svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 99, Name: "x"})
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 1})
	assert.Equal(t, []string{"name:required"}, fieldErrors(t, err))

	_, err = svc.DeleteProduct(ctx, &DeleteProductRequest{ID: 1})
	require.NoError(t, err)
	_, err = svc.GetProduct(ctx, &GetProductRequest{ID: 1})
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = svc.DeleteProduct(ctx, &DeleteProductRequest{ID: 1})
	require.ErrorIs(t, err, biz.ErrNotFound)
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
			_, err = svc.CreateProduct(ctx, &CreateProductRequest{Name: "x"})
		case "update":
			_, err = svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 1, Name: "x"})
		case "delete":
			_, err = svc.DeleteProduct(ctx, &DeleteProductRequest{ID: 1})
		case "find":
			_, err = svc.GetProduct(ctx, &GetProductRequest{ID: 1})
		case "list":
			_, err = svc.ListProduct(ctx, &ListProductRequest{})
		}
		assert.ErrorIs(t, err, biztest.ErrStorage, op)
	}
}

//drugox:if job

// TestPurgeInactiveProducts 检查清理停用超过 30 天的记录。
func TestPurgeInactiveProducts(t *testing.T) {
	svc, repo := newService(t)
	ctx := t.Context()
	_, err := svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 1, Name: "First", Status: biz.StatusInactive})
	require.NoError(t, err)
	repo.SetUpdatedAt(1, time.Now().Add(-31*24*time.Hour))
	_, err = svc.UpdateProduct(ctx, &UpdateProductRequest{ID: 2, Name: "Second", Status: biz.StatusInactive})
	require.NoError(t, err)

	reply, err := svc.PurgeInactiveProducts(ctx, &PurgeInactiveProductsRequest{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, reply.Deleted, "only the record inactive for more than 30 days")
	_, err = svc.GetProduct(ctx, &GetProductRequest{ID: 1})
	require.ErrorIs(t, err, biz.ErrNotFound)
}

//drugox:end
