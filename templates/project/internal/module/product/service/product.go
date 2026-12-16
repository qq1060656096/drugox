// Package service 是本模块的应用层（对应 Kratos 的 service）：定义各入口共用的请求和返回类型，
// 校验请求，转成 biz.Product 调用 biz.ProductUsecase，再把结果转成返回类型。不写业务规则，业务规则在 biz。
//
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 CreateProduct，收 *CreateProductRequest、
// 返回 *CreateProductReply。这里没有 proto，请求和返回类型是普通的 Go 结构体，json 标签就是 HTTP 的字段名。
//
// 它不知道是谁在调用：HTTP、命令行、队列消费者、任务都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error            请求没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound          记录不存在
//	bizdb.ErrUnknownTenant   分租户的模块（见 data.Tenancy）在 ctx 里没有租户，或者这个租户没有库
//	其他错误                 原样返回（如数据库故障）
//
// 怎么把它们转成 HTTP 状态码、命令行的错误输出，由 entry 包决定。
package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
)

// 分页的默认值：ListProductRequest 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
)

// 请求类型的 json 标签名既是 HTTP 请求体的字段名，也是校验错误里的字段名；校验规则写在 validate 标签里。

// CreateProductRequest 是 CreateProduct 的请求。
type CreateProductRequest struct {
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description" validate:"max=2000"`
	// Status 是状态：active 或 inactive，不传时是 active。
	Status string `json:"status" validate:"omitempty,oneof=active inactive"`
}

// UpdateProductRequest 是 UpdateProduct 的请求：用 Name、Description、Status 整体替换 ID 为 ID 的记录。
type UpdateProductRequest struct {
	// ID 是要修改的记录的 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description" validate:"max=2000"`
	// Status 是状态：active 或 inactive，不传时是 active。
	Status string `json:"status" validate:"omitempty,oneof=active inactive"`
}

// DeleteProductRequest 是 DeleteProduct 的请求。
type DeleteProductRequest struct {
	// ID 是要删除的记录的 ID。
	ID uint64 `json:"id"`
}

// GetProductRequest 是 GetProduct 的请求。
type GetProductRequest struct {
	// ID 是要读取的记录的 ID。
	ID uint64 `json:"id"`
}

// ListProductRequest 是 ListProduct 的请求：分页的条件。
type ListProductRequest struct {
	// Page 是页码，从 1 开始，为 0 时是 1。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Product 是返回给调用方的一条记录，CreateProductReply、UpdateProductReply、GetProductReply 里都是它。
type Product struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// CreateProductReply 是 CreateProduct 的返回：保存后的整条记录。嵌入的 Product 在 JSON 里平铺，没有外层。
type CreateProductReply struct {
	Product
}

// UpdateProductReply 是 UpdateProduct 的返回：修改后的整条记录。
type UpdateProductReply struct {
	Product
}

// DeleteProductReply 是 DeleteProduct 的返回，没有内容。
type DeleteProductReply struct{}

// GetProductReply 是 GetProduct 的返回：一条记录。
type GetProductReply struct {
	Product
}

// ListProductReply 是 ListProduct 的返回：一页记录。
type ListProductReply struct {
	// Items 是这一页的记录，没有时是空数组。
	Items []Product `json:"items"`
	// Total 是记录总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// toProduct 把 biz.Product 转成 Product。两者字段相同，可以直接转换；
// 以后 biz.Product 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func toProduct(p *biz.Product) Product { return Product(*p) }

// ProductService 是本模块的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type ProductService struct {
	uc *biz.ProductUsecase
	//drugox:if queue
	producer Producer // 发送新建事件的生产者，为 nil 时不发送，见 event.go
	topic    string   // 新建事件的 topic
	//drugox:end
}

//drugox:if queue

// NewProductService 创建 ProductService，opts 见 WithEvents。
func NewProductService(uc *biz.ProductUsecase, opts ...Option) *ProductService {
	s := &ProductService{uc: uc}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

//drugox:else

// // NewProductService 创建 ProductService。
// func NewProductService(uc *biz.ProductUsecase) *ProductService {
// 	return &ProductService{uc: uc}
// }

//drugox:end

// CreateProduct 新建记录，返回保存后的整条记录。
func (s *ProductService) CreateProduct(ctx context.Context, req *CreateProductRequest) (*CreateProductReply, error) {
	in := *req // 不修改调用方的请求
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	p, err := s.uc.CreateProduct(ctx, &biz.Product{Name: in.Name, Description: in.Description, Status: in.Status})
	if err != nil {
		return nil, err
	}
	reply := &CreateProductReply{Product: toProduct(p)}
	//drugox:if queue
	// 保存后发新建事件。发送失败时返回错误，但记录已经保存了，见 publishCreated
	if err := s.publishCreated(ctx, reply.Product); err != nil {
		return nil, err
	}
	//drugox:end
	return reply, nil
}

// UpdateProduct 用请求整体替换记录，返回修改后的整条记录。
func (s *ProductService) UpdateProduct(ctx context.Context, req *UpdateProductRequest) (*UpdateProductReply, error) {
	in := *req
	in.Name, in.Description = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description)
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	p, err := s.uc.UpdateProduct(ctx, &biz.Product{ID: in.ID, Name: in.Name, Description: in.Description, Status: in.Status})
	if err != nil {
		return nil, err
	}
	return &UpdateProductReply{Product: toProduct(p)}, nil
}

// DeleteProduct 删除一条记录。
func (s *ProductService) DeleteProduct(ctx context.Context, req *DeleteProductRequest) (*DeleteProductReply, error) {
	if err := s.uc.DeleteProduct(ctx, req.ID); err != nil {
		return nil, err
	}
	return &DeleteProductReply{}, nil
}

// GetProduct 返回一条记录。
func (s *ProductService) GetProduct(ctx context.Context, req *GetProductRequest) (*GetProductReply, error) {
	p, err := s.uc.GetProduct(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	return &GetProductReply{Product: toProduct(p)}, nil
}

// ListProduct 按 ID 倒序（新的在前）分页列出记录。
func (s *ProductService) ListProduct(ctx context.Context, req *ListProductRequest) (*ListProductReply, error) {
	if err := mvalid.Validate(ctx, req); err != nil {
		return nil, err
	}
	page, size := cmp.Or(req.Page, defaultPage), cmp.Or(req.Size, defaultSize)
	items, total, err := s.uc.ListProduct(ctx, page, size)
	if err != nil {
		return nil, err
	}
	reply := &ListProductReply{Items: make([]Product, 0, len(items)), Total: total, Page: page, Size: size}
	for _, p := range items {
		reply.Items = append(reply.Items, toProduct(p))
	}
	return reply, nil
}

//drugox:if job

// PurgeInactiveProductsRequest 是 PurgeInactiveProducts 的请求，没有参数。
type PurgeInactiveProductsRequest struct{}

// PurgeInactiveProductsReply 是 PurgeInactiveProducts 的返回。
type PurgeInactiveProductsReply struct {
	// Deleted 是删除的条数。
	Deleted int64 `json:"deleted"`
}

// PurgeInactiveProducts 清理停用超过 30 天的记录，返回删除的条数，后台任务 purge_inactive 调用它。
func (s *ProductService) PurgeInactiveProducts(ctx context.Context, _ *PurgeInactiveProductsRequest) (*PurgeInactiveProductsReply, error) {
	n, err := s.uc.PurgeInactiveProducts(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	return &PurgeInactiveProductsReply{Deleted: n}, nil
}

//drugox:end
