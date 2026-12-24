package biz

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"
)

// 商品的状态，写在 Goods.Status 里，和表 goods 的 status 列一样。
const (
	// StatusOnSale 是上架，新建、修改没指定状态时用它。
	StatusOnSale = 1
	// StatusOffSale 是下架。
	StatusOffSale = 2
)

// 分页的默认值：ListGoodsParams 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
)

// ErrNotFound 表示当前租户没有这个商品：可能不存在，也可能是别家的，两种不区分。GoodsRepo 的实现找不到时返回它。
var ErrNotFound = errors.New("goods: not found")

// Goods 是当前租户的一个商品，是业务对象：不带 json、validate 标签，新的商品用 NewGoods 造。
type Goods struct {
	// ID 是商品的唯一标识，新建时由 GoodsRepo 填上。
	ID uint64
	// Name 是商品名。
	Name string
	// Price 是单价，单位是分。
	Price int64
	// Status 是状态：StatusOnSale 或 StatusOffSale。
	Status int
	// CreatedAt 是创建时间（UTC），精确到微秒。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（UTC），精确到微秒。
	UpdatedAt time.Time
}

// 参数类型的校验规则写在 validate 标签里；json 标签名是校验错误里的字段名，和 service 里对应的 Input 的一样。

// CreateGoodsParams 是 NewGoods 和 GoodsUsecase.CreateGoods 的参数。
type CreateGoodsParams struct {
	// Name 是商品名，去掉首尾空白后必填，最长 128 个字符；不要求唯一，重名时也新建一个商品。
	Name string `json:"name" validate:"required,max=128"`
	// Price 是单价，单位是分，必填，不小于 0。用指针分清 0 和没有传。
	Price *int64 `json:"price" validate:"required,min=0"`
	// Status 是状态：1 上架，2 下架，为 0 时是上架。
	Status int `json:"status" validate:"omitempty,oneof=1 2"`
}

// UpdateGoodsParams 是 GoodsUsecase.UpdateGoods 的参数：用 Name、Price、Status 整体替换 ID 为 ID 的商品。
type UpdateGoodsParams struct {
	// ID 是要修改的商品的 ID。
	ID uint64 `json:"-"`
	// Name 是商品名，去掉首尾空白后必填，最长 128 个字符。
	Name string `json:"name" validate:"required,max=128"`
	// Price 是单价，单位是分，必填，不小于 0。用指针分清 0 和没有传。
	Price *int64 `json:"price" validate:"required,min=0"`
	// Status 是状态：1 上架，2 下架，为 0 时是上架。
	Status int `json:"status" validate:"omitempty,oneof=1 2"`
}

// ListGoodsParams 是 GoodsUsecase.ListGoods 的参数：分页的条件。
type ListGoodsParams struct {
	// Page 是页码，1~1000000，为 0 时是 1。有上限是为了算偏移量 (Page-1)*Size 时不溢出，
	// 页码太大时溢出成负数，数据库会忽略偏移量，又返回第一页。
	Page int `json:"page" validate:"omitempty,min=1,max=1000000"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// GoodsPage 是 GoodsUsecase.ListGoods 的返回：一页商品。
type GoodsPage struct {
	// Items 是这一页的商品。
	Items []*Goods
	// Total 是当前租户的商品总数。
	Total int64
	// Page 是页码，已经填上默认值。
	Page int
	// Size 是每页条数，已经填上默认值。
	Size int
}

// NewGoods 按 p 造一个新商品，now 是创建时间：去掉名字首尾的空白，没指定状态时是上架，再按 p 的 validate 标签校验，
// 不合法时返回 *mvalid.Error。返回的商品还没有 ID，由 GoodsRepo 的 Save 填上。
func NewGoods(ctx context.Context, p CreateGoodsParams, now time.Time) (*Goods, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Status = cmp.Or(p.Status, StatusOnSale)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return &Goods{Name: p.Name, Price: *p.Price, Status: p.Status, CreatedAt: now, UpdatedAt: now}, nil
}

// GoodsRepo 是 GoodsUsecase 需要的存取接口（接口定义在使用方），data 包实现它。
// 每个方法都只管 ctx 里那家租户的商品；按 ID 操作时商品不存在、或者是别家的，都返回 ErrNotFound。
type GoodsRepo interface {
	// Save 保存新商品 g，返回保存后的整个商品（填上 ID），不修改 g。
	Save(ctx context.Context, g *Goods) (*Goods, error)
	// Update 按 g.ID 替换名字、单价、状态和 UpdatedAt，返回修改后的整个商品（包括 CreatedAt），不修改 g。
	Update(ctx context.Context, g *Goods) (*Goods, error)
	// FindByID 返回 ID 为 id 的商品。
	FindByID(ctx context.Context, id uint64) (*Goods, error)
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 个商品，以及商品总数。
	List(ctx context.Context, page, size int) ([]*Goods, int64, error)
	// Delete 删除 ID 为 id 的商品。
	Delete(ctx context.Context, id uint64) error
}

// GoodsUsecase 是商品的业务规则：整理、校验参数，新建、修改没指定状态时是上架，列表没指定页码、每页条数时用默认值。
// 参数没通过校验时返回 *mvalid.Error。
type GoodsUsecase struct {
	repo  GoodsRepo
	clock func() time.Time
}

// Option 是 NewGoodsUsecase 的选项。
type Option func(*GoodsUsecase)

// WithClock 把取当前时间的函数换成 now，默认是 time.Now；测试用它固定时间。
func WithClock(now func() time.Time) Option {
	return func(uc *GoodsUsecase) { uc.clock = now }
}

// NewGoodsUsecase 创建 GoodsUsecase。
func NewGoodsUsecase(repo GoodsRepo, opts ...Option) *GoodsUsecase {
	uc := &GoodsUsecase{repo: repo, clock: time.Now}
	for _, opt := range opts {
		opt(uc)
	}
	return uc
}

// now 返回当前时间（UTC），截到微秒，和表里时间列的精度一致：保存后返回的时间和之后从库里读出来的相同。
func (uc *GoodsUsecase) now() time.Time { return uc.clock().UTC().Truncate(time.Microsecond) }

// CreateGoods 用 NewGoods 按 p 造一个新商品并保存，返回保存后的整个商品。
func (uc *GoodsUsecase) CreateGoods(ctx context.Context, p CreateGoodsParams) (*Goods, error) {
	g, err := NewGoods(ctx, p, uc.now())
	if err != nil {
		return nil, err
	}
	return uc.repo.Save(ctx, g)
}

// UpdateGoods 用 p 整体替换 ID 为 p.ID 的商品的名字、单价和状态：去掉名字首尾的空白，没指定状态时是上架，
// 再校验，返回修改后的整个商品。p 不合法时返回 *mvalid.Error，商品不存在时返回 ErrNotFound。
func (uc *GoodsUsecase) UpdateGoods(ctx context.Context, p UpdateGoodsParams) (*Goods, error) {
	p.Name = strings.TrimSpace(p.Name)
	p.Status = cmp.Or(p.Status, StatusOnSale)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return uc.repo.Update(ctx, &Goods{ID: p.ID, Name: p.Name, Price: *p.Price, Status: p.Status, UpdatedAt: uc.now()})
}

// DeleteGoods 删除 ID 为 id 的商品，不存在时返回 ErrNotFound。
func (uc *GoodsUsecase) DeleteGoods(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}

// GetGoods 返回 ID 为 id 的商品，不存在时返回 ErrNotFound。
func (uc *GoodsUsecase) GetGoods(ctx context.Context, id uint64) (*Goods, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListGoods 按 ID 倒序（新的在前）返回 p 指定的一页商品和总数；p 没指定页码时是第 1 页，没指定每页条数时是 20 个。
// p 不合法时返回 *mvalid.Error。
func (uc *GoodsUsecase) ListGoods(ctx context.Context, p ListGoodsParams) (*GoodsPage, error) {
	p.Page, p.Size = cmp.Or(p.Page, defaultPage), cmp.Or(p.Size, defaultSize)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	items, total, err := uc.repo.List(ctx, p.Page, p.Size)
	if err != nil {
		return nil, err
	}
	return &GoodsPage{Items: items, Total: total, Page: p.Page, Size: p.Size}, nil
}
