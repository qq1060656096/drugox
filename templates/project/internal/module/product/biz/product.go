// Package biz 是本模块的业务层（对应 Kratos 的 biz）：领域对象 Product、存取接口 ProductRepo 和业务规则 ProductUsecase。
//
// 它不依赖 HTTP、数据库和缓存：ProductRepo 由 data 包实现，service 包把请求转成 Product 后调用 ProductUsecase。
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

//drugox:if job

// 清理停用记录的规则，见 ProductUsecase.PurgeInactiveProducts。
const (
	// InactiveRetention 是停用的记录保留的时间：停用后（最后修改时间算起）超过这么久就被清理。
	InactiveRetention = 30 * 24 * time.Hour
	// PurgeBatch 是清理时每批删除的条数：每批是一次短的删除，不长时间锁表。
	PurgeBatch = 500
)

//drugox:end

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

// ProductRepo 是 ProductUsecase 需要的存取接口（接口定义在使用方），data 包实现它。方法名照 Kratos 的仓储：
// Save、Update、FindByID、List、Delete。按 ID 操作时记录不存在返回 ErrNotFound。
type ProductRepo interface {
	// Save 保存新记录 p，返回保存后的整条记录（填上 ID、CreatedAt、UpdatedAt），不修改 p。
	Save(ctx context.Context, p *Product) (*Product, error)
	// Update 按 p.ID 替换名称、描述和状态，返回修改后的整条记录（包括 CreatedAt、UpdatedAt），不修改 p。
	Update(ctx context.Context, p *Product) (*Product, error)
	// FindByID 返回 ID 为 id 的记录。
	FindByID(ctx context.Context, id uint64) (*Product, error)
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
	List(ctx context.Context, page, size int) ([]*Product, int64, error)
	// Delete 删除 ID 为 id 的记录。
	Delete(ctx context.Context, id uint64) error
	//drugox:if job
	// PurgeInactive 删除状态是停用、最后修改时间早于 before 的记录，每批最多 batch 条，删完为止，返回删除的条数。
	// 分租户时处理所有租户的记录。
	PurgeInactive(ctx context.Context, before time.Time, batch int) (int64, error)
	//drugox:end
}

// ProductUsecase 是本模块的业务规则：新建、修改没指定状态时是启用。方法名照 Kratos：动词加实体名，
// 和 service 里调用它的方法同名。
type ProductUsecase struct {
	repo ProductRepo
}

// NewProductUsecase 创建 ProductUsecase。
func NewProductUsecase(repo ProductRepo) *ProductUsecase {
	return &ProductUsecase{repo: repo}
}

// CreateProduct 新建记录 p，没指定状态时是启用，返回保存后的整条记录。
func (uc *ProductUsecase) CreateProduct(ctx context.Context, p *Product) (*Product, error) {
	c := *p // 不修改调用方的 p
	c.Status = cmp.Or(c.Status, StatusActive)
	return uc.repo.Save(ctx, &c)
}

// UpdateProduct 用 p 整体替换 ID 为 p.ID 的记录的名称、描述和状态，没指定状态时是启用，
// 返回修改后的整条记录。记录不存在时返回 ErrNotFound。
func (uc *ProductUsecase) UpdateProduct(ctx context.Context, p *Product) (*Product, error) {
	c := *p
	c.Status = cmp.Or(c.Status, StatusActive)
	return uc.repo.Update(ctx, &c)
}

// DeleteProduct 删除 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) DeleteProduct(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}

// GetProduct 返回 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) GetProduct(ctx context.Context, id uint64) (*Product, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListProduct 返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
func (uc *ProductUsecase) ListProduct(ctx context.Context, page, size int) ([]*Product, int64, error) {
	return uc.repo.List(ctx, page, size)
}

//drugox:if job

// PurgeInactiveProducts 清理停用超过 InactiveRetention 的记录，每批 PurgeBatch 条，now 是当前时间，返回删除的条数。
func (uc *ProductUsecase) PurgeInactiveProducts(ctx context.Context, now time.Time) (int64, error) {
	return uc.repo.PurgeInactive(ctx, now.Add(-InactiveRetention), PurgeBatch)
}

//drugox:end
