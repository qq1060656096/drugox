package service

import (
	"strings"
	"testing"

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

// TestList 检查分页默认值、倒序和查询参数校验。
func TestList(t *testing.T) {
	svc, _ := newService(t)
	out, err := svc.List(t.Context(), ListQuery{})
	require.NoError(t, err)
	assert.Equal(t, int64(3), out.Total)
	assert.Equal(t, []int{1, 20}, []int{out.Page, out.Size})
	require.Len(t, out.Items, 3)
	assert.Equal(t, uint64(3), out.Items[0].ID, "newest first")

	out, err = svc.List(t.Context(), ListQuery{Page: 9})
	require.NoError(t, err)
	require.NotNil(t, out.Items, "items is an empty array, not null, when there are none")
	assert.Empty(t, out.Items)

	_, err = svc.List(t.Context(), ListQuery{Page: -1, Size: 101})
	assert.Equal(t, []string{"page:min", "size:max"}, fieldErrors(t, err))
}

// TestCreate 检查新建时的去空白、默认状态和输入校验。
func TestCreate(t *testing.T) {
	svc, _ := newService(t)
	out, err := svc.Create(t.Context(), Input{Name: "  Pen  ", Description: " blue "})
	require.NoError(t, err)
	assert.Equal(t, "Pen", out.Name)
	assert.Equal(t, "blue", out.Description)
	assert.Equal(t, biz.StatusActive, out.Status)
	assert.Equal(t, uint64(4), out.ID)

	for _, tt := range []struct {
		name string
		in   Input
		want []string
	}{
		{"name missing", Input{Name: "   "}, []string{"name:required"}},
		{"name too long", Input{Name: strings.Repeat("x", 101)}, []string{"name:max"}},
		{"bad status", Input{Name: "Pen", Status: "gone"}, []string{"status:oneof"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := svc.Create(t.Context(), tt.in)
			assert.Equal(t, tt.want, fieldErrors(t, err))
		})
	}
}

// TestUpdateGetDelete 检查修改、读取和删除，以及记录不存在时的错误。
func TestUpdateGetDelete(t *testing.T) {
	svc, _ := newService(t)
	ctx := t.Context()
	out, err := svc.Update(ctx, 1, Input{Name: "Renamed", Status: biz.StatusInactive})
	require.NoError(t, err)
	assert.Equal(t, "Renamed", out.Name)
	got, err := svc.Get(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, biz.StatusInactive, got.Status)

	_, err = svc.Update(ctx, 99, Input{Name: "x"})
	require.ErrorIs(t, err, biz.ErrNotFound)
	_, err = svc.Update(ctx, 1, Input{})
	assert.Equal(t, []string{"name:required"}, fieldErrors(t, err))

	require.NoError(t, svc.Delete(ctx, 1))
	_, err = svc.Get(ctx, 1)
	require.ErrorIs(t, err, biz.ErrNotFound)
	require.ErrorIs(t, svc.Delete(ctx, 1), biz.ErrNotFound)
}

// TestStorageErrors 检查数据库故障原样返回。
func TestStorageErrors(t *testing.T) {
	svc, repo := newService(t)
	for _, op := range []string{"list", "get", "create", "update", "delete"} {
		repo.FailOn = op
		var err error
		switch op {
		case "list":
			_, err = svc.List(t.Context(), ListQuery{})
		case "get":
			_, err = svc.Get(t.Context(), 1)
		case "create":
			_, err = svc.Create(t.Context(), Input{Name: "x"})
		case "update":
			_, err = svc.Update(t.Context(), 1, Input{Name: "x"})
		case "delete":
			err = svc.Delete(t.Context(), 1)
		}
		assert.ErrorIs(t, err, biztest.ErrStorage, op)
	}
}
