//drugox:file crud

package biz

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"
)

// 记录的状态，写在 Product.Status 里。
const (
	// StatusActive 是启用，新建、修改没指定状态时用它。
	StatusActive = "active"
	// StatusInactive 是停用。
	StatusInactive = "inactive"
)

// 分页的默认值：ListProductParams 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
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

// Product 是本模块的一条记录，是业务对象：不带 json、validate 标签，新的记录用 NewProduct 造。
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

// 参数类型的校验规则写在 validate 标签里；json 标签名是校验错误里的字段名，和 service 里对应的 Input 的一样。

// CreateProductParams 是 NewProduct 和 ProductUsecase.CreateProduct 的参数。
type CreateProductParams struct {
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符；不要求唯一，重名时也新建一条记录。
	Name string `json:"name" validate:"required,max=100"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description" validate:"max=2000"`
	// Status 是状态：active 或 inactive，为空时是 active。
	Status string `json:"status" validate:"omitempty,oneof=active inactive"`
}

// UpdateProductParams 是 ProductUsecase.UpdateProduct 的参数：用 Name、Description、Status 整体替换 ID 为 ID 的记录。
type UpdateProductParams struct {
	// ID 是要修改的记录的 ID。
	ID uint64 `json:"-"`
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description" validate:"max=2000"`
	// Status 是状态：active 或 inactive，为空时是 active。
	Status string `json:"status" validate:"omitempty,oneof=active inactive"`
}

// ListProductParams 是 ProductUsecase.ListProduct 的参数：分页的条件。
type ListProductParams struct {
	// Page 是页码，1~1000000，为 0 时是 1。有上限是为了算偏移量 (Page-1)*Size 时不溢出，
	// 页码太大时溢出成负数，数据库会忽略偏移量，又返回第一页。
	Page int `json:"page" validate:"omitempty,min=1,max=1000000"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// ProductPage 是 ProductUsecase.ListProduct 的返回：一页记录。
type ProductPage struct {
	// Items 是这一页的记录。
	Items []*Product
	// Total 是记录总数。
	Total int64
	// Page 是页码，已经填上默认值。
	Page int
	// Size 是每页条数，已经填上默认值。
	Size int
}

// NewProduct 按 p 造一条新记录：去掉名称、描述首尾的空白，没指定状态时是启用，再按 p 的 validate 标签校验，
// 不合法时返回 *mvalid.Error。返回的记录还没有 ID 和时间，由 ProductRepo 的 Save 填上。
func NewProduct(ctx context.Context, p CreateProductParams) (*Product, error) {
	p.Name, p.Description = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description)
	p.Status = cmp.Or(p.Status, StatusActive)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return &Product{Name: p.Name, Description: p.Description, Status: p.Status}, nil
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
	PurgeInactive(ctx context.Context, before time.Time, batch int) (int64, error)
	//drugox:end
}

// ProductUsecase 是本模块的业务规则：整理、校验参数，新建、修改没指定状态时是启用，列表没指定页码、每页条数时
// 用默认值。参数没通过校验时返回 *mvalid.Error。方法名照 Kratos：动词加实体名，和 service 里调用它的方法同名。
type ProductUsecase struct {
	repo ProductRepo
}

// NewProductUsecase 创建 ProductUsecase。
func NewProductUsecase(repo ProductRepo) *ProductUsecase {
	return &ProductUsecase{repo: repo}
}

// CreateProduct 用 NewProduct 按 p 造一条新记录并保存，返回保存后的整条记录。
func (uc *ProductUsecase) CreateProduct(ctx context.Context, p CreateProductParams) (*Product, error) {
	item, err := NewProduct(ctx, p)
	if err != nil {
		return nil, err
	}
	return uc.repo.Save(ctx, item)
}

// UpdateProduct 用 p 整体替换 ID 为 p.ID 的记录的名称、描述和状态：去掉名称、描述首尾的空白，没指定状态时是启用，
// 再校验，返回修改后的整条记录。p 不合法时返回 *mvalid.Error，记录不存在时返回 ErrNotFound。
func (uc *ProductUsecase) UpdateProduct(ctx context.Context, p UpdateProductParams) (*Product, error) {
	p.Name, p.Description = strings.TrimSpace(p.Name), strings.TrimSpace(p.Description)
	p.Status = cmp.Or(p.Status, StatusActive)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return uc.repo.Update(ctx, &Product{ID: p.ID, Name: p.Name, Description: p.Description, Status: p.Status})
}

// DeleteProduct 删除 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) DeleteProduct(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}

// GetProduct 返回 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *ProductUsecase) GetProduct(ctx context.Context, id uint64) (*Product, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListProduct 按 ID 倒序（新的在前）返回 p 指定的一页记录和记录总数；p 没指定页码时是第 1 页，没指定每页条数时是 20 条。
// p 不合法时返回 *mvalid.Error。
func (uc *ProductUsecase) ListProduct(ctx context.Context, p ListProductParams) (*ProductPage, error) {
	p.Page, p.Size = cmp.Or(p.Page, defaultPage), cmp.Or(p.Size, defaultSize)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	items, total, err := uc.repo.List(ctx, p.Page, p.Size)
	if err != nil {
		return nil, err
	}
	return &ProductPage{Items: items, Total: total, Page: p.Page, Size: p.Size}, nil
}

//drugox:if job

// PurgeInactiveProducts 清理停用超过 InactiveRetention 的记录，每批 PurgeBatch 条，now 是当前时间，返回删除的条数。
func (uc *ProductUsecase) PurgeInactiveProducts(ctx context.Context, now time.Time) (int64, error) {
	return uc.repo.PurgeInactive(ctx, now.Add(-InactiveRetention), PurgeBatch)
}

//drugox:end
