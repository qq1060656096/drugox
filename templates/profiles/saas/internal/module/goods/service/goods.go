package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/goods/biz"
)

// Input 的 json 标签名是 HTTP 请求体的字段名。校验规则不写在这里：写在 biz 里同名的 Params 上，
// 如 CreateGoodsInput 的规则在 biz.CreateGoodsParams 上。

// CreateGoodsInput 是 CreateGoods 的输入。
type CreateGoodsInput struct {
	// Name 是商品名，去掉首尾空白后必填，最长 128 个字符；不要求唯一，重名时也新建一个商品。
	Name string `json:"name"`
	// Price 是单价，单位是分，必填，不小于 0。
	Price *int64 `json:"price"`
	// Status 是状态：1 上架，2 下架，不传时是上架。
	Status int `json:"status"`
}

// UpdateGoodsInput 是 UpdateGoods 的输入：用 Name、Price、Status 整体替换 ID 为 ID 的商品。
type UpdateGoodsInput struct {
	// ID 是要修改的商品的 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Name 是商品名，去掉首尾空白后必填，最长 128 个字符。
	Name string `json:"name"`
	// Price 是单价，单位是分，必填，不小于 0；漏传时返回错误，不会把单价改成 0。
	Price *int64 `json:"price"`
	// Status 是状态：1 上架，2 下架，不传时是上架。
	Status int `json:"status"`
}

// ListGoodsInput 是 ListGoods 的输入：分页的条件。
type ListGoodsInput struct {
	// Page 是页码，1~1000000，为 0 时是 1。
	Page int `json:"page"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size"`
}

// GoodsOutput 是返回给调用方的一个商品，CreateGoods、UpdateGoods、GetGoods 都返回它。不带租户 ID。
type GoodsOutput struct {
	// ID 是商品 ID。
	ID uint64 `json:"goods_id"`
	// Name 是商品名。
	Name string `json:"name"`
	// Price 是单价，单位是分。
	Price int64 `json:"price"`
	// Status 是状态：1 上架，2 下架。
	Status int `json:"status"`
	// CreatedAt 是创建时间（UTC）。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 是最后修改时间（UTC）。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListGoodsOutput 是 ListGoods 的输出：一页商品。
type ListGoodsOutput struct {
	// Items 是这一页的商品，没有时是空数组。
	Items []GoodsOutput `json:"items"`
	// Total 是当前租户的商品总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// toGoodsOutput 把 biz.Goods 转成 GoodsOutput。两者字段相同，可以直接转换；
// 以后 biz.Goods 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func toGoodsOutput(g *biz.Goods) GoodsOutput { return GoodsOutput(*g) }

// GoodsService 是商品模块的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type GoodsService struct {
	uc *biz.GoodsUsecase
}

// NewGoodsService 创建 GoodsService。
func NewGoodsService(uc *biz.GoodsUsecase) *GoodsService {
	return &GoodsService{uc: uc}
}

// CreateGoods 新建商品，返回保存后的整个商品。in 不合法时返回 *mvalid.Error。
func (s *GoodsService) CreateGoods(ctx context.Context, in *CreateGoodsInput) (*GoodsOutput, error) {
	var g *biz.Goods
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		g, err = s.uc.CreateGoods(ctx, biz.CreateGoodsParams{Name: in.Name, Price: in.Price, Status: in.Status})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toGoodsOutput(g)
	return &out, nil
}

// UpdateGoods 用 in 整体替换商品，返回修改后的整个商品。in 不合法时返回 *mvalid.Error。
func (s *GoodsService) UpdateGoods(ctx context.Context, in *UpdateGoodsInput) (*GoodsOutput, error) {
	var g *biz.Goods
	err := iscope.Business.Transaction(ctx, func(ctx context.Context) error {
		var err error
		g, err = s.uc.UpdateGoods(ctx, biz.UpdateGoodsParams{ID: in.ID, Name: in.Name, Price: in.Price, Status: in.Status})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toGoodsOutput(g)
	return &out, nil
}

// DeleteGoods 删除 ID 为 id 的商品。
func (s *GoodsService) DeleteGoods(ctx context.Context, id uint64) error {
	return iscope.Business.Use(ctx, func(ctx context.Context) error {
		return s.uc.DeleteGoods(ctx, id)
	})
}

// GetGoods 返回 ID 为 id 的商品。
func (s *GoodsService) GetGoods(ctx context.Context, id uint64) (*GoodsOutput, error) {
	var g *biz.Goods
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		g, err = s.uc.GetGoods(ctx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toGoodsOutput(g)
	return &out, nil
}

// ListGoods 按 ID 倒序（新的在前）分页列出商品。in 不合法时返回 *mvalid.Error。
func (s *GoodsService) ListGoods(ctx context.Context, in *ListGoodsInput) (*ListGoodsOutput, error) {
	var page *biz.GoodsPage
	err := iscope.Business.Use(ctx, func(ctx context.Context) error {
		var err error
		page, err = s.uc.ListGoods(ctx, biz.ListGoodsParams{Page: in.Page, Size: in.Size})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := &ListGoodsOutput{Items: make([]GoodsOutput, 0, len(page.Items)), Total: page.Total, Page: page.Page, Size: page.Size}
	for _, g := range page.Items {
		out.Items = append(out.Items, toGoodsOutput(g))
	}
	return out, nil
}
