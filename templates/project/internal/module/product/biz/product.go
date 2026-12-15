// Package biz 是本模块的业务层：领域对象 Product、存取接口 ProductRepo 和业务规则 ProductUsecase。
//
// 它不依赖 HTTP、数据库和缓存：ProductRepo 由 data 包实现，service 包把输入转成 Product 后调用 ProductUsecase。
// 单元测试把 ProductRepo 换成 biztest 包里的内存实现。
package biz

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// 记录的状态，写在 Product.Status 里。
const (
	// StatusActive 是启用，新建、修改没指定状态时用它。
	StatusActive = "active"
	// StatusInactive 是停用。
	StatusInactive = "inactive"
)

// ErrNotFound 表示记录不存在，ProductRepo 的实现找不到记录时返回它。
var ErrNotFound = errors.New("product: not found")

// Product 是本模块的一条记录。
type Product struct {
	// ID 是记录的唯一标识，新建时由 ProductRepo 填上。
	ID uint64
	// Name 是名称。
	Name string
	// Description 是描述。
	Description string
	// Status 是状态：StatusActive 或 StatusInactive。
	Status string
	// CreatedAt 是创建时间，新建时由 ProductRepo 填上。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间，新建、修改时由 ProductRepo 填上。
	UpdatedAt time.Time
}

// ProductRepo 是 ProductUsecase 需要的存取接口（接口定义在使用方），data 包实现它。找不到记录时返回 ErrNotFound。
type ProductRepo interface {
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
	List(ctx context.Context, page, size int) ([]Product, int64, error)
	// Get 返回 ID 为 id 的记录。
	Get(ctx context.Context, id uint64) (Product, error)
	// Create 保存新记录 p，并填上 p.ID、p.CreatedAt、p.UpdatedAt。
	Create(ctx context.Context, p *Product) error
	// Update 按 p.ID 替换名称、描述和状态，并把 p 更新成修改后的整条记录（包括 CreatedAt、UpdatedAt）。
	Update(ctx context.Context, p *Product) error
	// Delete 删除 ID 为 id 的记录。
	Delete(ctx context.Context, id uint64) error
}

// ProductUsecase 是本模块的业务规则：新建、修改没指定状态时是启用。
type ProductUsecase struct {
	repo ProductRepo
}

// NewProductUsecase 创建 ProductUsecase。
func NewProductUsecase(repo ProductRepo) *ProductUsecase {
	return &ProductUsecase{repo: repo}
}

// List 返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
func (uc *ProductUsecase) List(ctx context.Context, page, size int) ([]Product, int64, error) {
	return uc.repo.List(ctx, page, size)
}

// Get 返回 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) Get(ctx context.Context, id uint64) (Product, error) {
	return uc.repo.Get(ctx, id)
}

// Create 新建记录 p，没指定状态时是启用；成功后 p 里是保存后的整条记录。
func (uc *ProductUsecase) Create(ctx context.Context, p *Product) error {
	p.Status = cmp.Or(p.Status, StatusActive)
	return uc.repo.Create(ctx, p)
}

// Update 用 p 整体替换 ID 为 p.ID 的记录的名称、描述和状态，没指定状态时是启用；
// 成功后 p 里是修改后的整条记录。记录不存在时返回 ErrNotFound。
func (uc *ProductUsecase) Update(ctx context.Context, p *Product) error {
	p.Status = cmp.Or(p.Status, StatusActive)
	return uc.repo.Update(ctx, p)
}

// Delete 删除 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) Delete(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}
