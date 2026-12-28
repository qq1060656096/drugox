package service

//drugox:if crud

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
)

// Input 的 json 标签名是 HTTP 请求体的字段名。校验规则不写在这里：写在 biz 里同名的 Params 上，
// 如 CreateProductInput 的规则在 biz.CreateProductParams 上。

// CreateProductInput 是 CreateProduct 的输入。
type CreateProductInput struct {
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符；不要求唯一，重名时也新建一条记录。
	Name string `json:"name"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description"`
	// Status 是状态：active 或 inactive，不传时是 active。
	Status string `json:"status"`
}

// UpdateProductInput 是 UpdateProduct 的输入：用 Name、Description、Status 整体替换 ID 为 ID 的记录。
type UpdateProductInput struct {
	// ID 是要修改的记录的 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description"`
	// Status 是状态：active 或 inactive，不传时是 active。
	Status string `json:"status"`
}

// ListProductInput 是 ListProduct 的输入：分页的条件。
type ListProductInput struct {
	// Page 是页码，1~1000000，为 0 时是 1。
	Page int `json:"page"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size"`
}

// ProductOutput 是返回给调用方的一条记录，CreateProduct、UpdateProduct、GetProduct 都返回它。
type ProductOutput struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListProductOutput 是 ListProduct 的输出：一页记录。
type ListProductOutput struct {
	// Items 是这一页的记录，没有时是空数组。
	Items []ProductOutput `json:"items"`
	// Total 是记录总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// toProductOutput 把 biz.Product 转成 ProductOutput。两者字段相同，可以直接转换；
// 以后 biz.Product 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func toProductOutput(p *biz.Product) ProductOutput { return ProductOutput(*p) }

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

// CreateProduct 新建记录，返回保存后的整条记录。in 不合法时返回 *mvalid.Error。
func (s *ProductService) CreateProduct(ctx context.Context, in *CreateProductInput) (*ProductOutput, error) {
	p, err := s.uc.CreateProduct(ctx, biz.CreateProductParams{Name: in.Name, Description: in.Description, Status: in.Status})
	if err != nil {
		return nil, err
	}
	out := toProductOutput(p)
	//drugox:if queue
	// 保存后发新建事件。发送失败时返回错误，但记录已经保存了，见 publishCreated
	if err := s.publishCreated(ctx, out); err != nil {
		return nil, err
	}
	//drugox:end
	return &out, nil
}

// UpdateProduct 用 in 整体替换记录，返回修改后的整条记录。in 不合法时返回 *mvalid.Error。
func (s *ProductService) UpdateProduct(ctx context.Context, in *UpdateProductInput) (*ProductOutput, error) {
	// 更新和读回必须在同一事务内完成，避免返回其他请求随后写入的值。
	var p *biz.Product
	err := mdb.Default.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		p, err = s.uc.UpdateProduct(txCtx, biz.UpdateProductParams{ID: in.ID, Name: in.Name, Description: in.Description, Status: in.Status})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toProductOutput(p)
	return &out, nil
}

// DeleteProduct 删除 ID 为 id 的记录。
func (s *ProductService) DeleteProduct(ctx context.Context, id uint64) error {
	return s.uc.DeleteProduct(ctx, id)
}

// GetProduct 返回 ID 为 id 的记录。
func (s *ProductService) GetProduct(ctx context.Context, id uint64) (*ProductOutput, error) {
	p, err := s.uc.GetProduct(ctx, id)
	if err != nil {
		return nil, err
	}
	out := toProductOutput(p)
	return &out, nil
}

// ListProduct 按 ID 倒序（新的在前）分页列出记录。in 不合法时返回 *mvalid.Error。
func (s *ProductService) ListProduct(ctx context.Context, in *ListProductInput) (*ListProductOutput, error) {
	page, err := s.uc.ListProduct(ctx, biz.ListProductParams{Page: in.Page, Size: in.Size})
	if err != nil {
		return nil, err
	}
	out := &ListProductOutput{Items: make([]ProductOutput, 0, len(page.Items)), Total: page.Total, Page: page.Page, Size: page.Size}
	for _, p := range page.Items {
		out.Items = append(out.Items, toProductOutput(p))
	}
	return out, nil
}

//drugox:if job

// PurgeInactiveProductsOutput 是 PurgeInactiveProducts 的输出。
type PurgeInactiveProductsOutput struct {
	// Deleted 是删除的条数。
	Deleted int64 `json:"deleted"`
}

// PurgeInactiveProducts 清理停用超过 30 天的记录，返回删除的条数，后台任务 purge_inactive 调用它。
func (s *ProductService) PurgeInactiveProducts(ctx context.Context) (*PurgeInactiveProductsOutput, error) {
	n, err := s.uc.PurgeInactiveProducts(ctx, time.Now())
	if err != nil {
		return nil, err
	}
	return &PurgeInactiveProductsOutput{Deleted: n}, nil
}

//drugox:end

//drugox:else

// // ProductService 是本模块的应用层，在模块的 Boot 里创建，交给 entry 包的消费者使用，可以并发使用。
// type ProductService struct{}

// // NewProductService 创建 ProductService。要用到配置、HTTP 客户端时加成参数和字段。
// func NewProductService() *ProductService {
// 	return &ProductService{}
// }

//drugox:end
