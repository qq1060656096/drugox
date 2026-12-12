// Package service 是 article 模块的应用层（对应 Kratos 的 service）：定义各入口共用的输入输出类型，
// 校验输入，转成 biz.Article 调用 biz.ArticleUsecase，再把结果转成输出。不写业务规则，业务规则在 biz。
//
// 它不知道是谁在调用：HTTP、命令行、队列消费者、常驻任务都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error     输入没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound   文章不存在
//	其他错误          原样返回（如数据库故障）
//
// 怎么把它们转成 HTTP 状态码、命令行的错误输出，由 entry 包决定。
package service

import (
	"cmp"
	"context"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/standard/internal/module/article/biz"
)

// 分页的默认值：ListQuery 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
)

// 输入类型的 json 标签名既是 HTTP 请求体的字段名，也是校验错误里的字段名；校验规则写在 validate 标签里。

// CreateInput 是新建文章的输入。
type CreateInput struct {
	// Title 是标题，必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Body 是正文，最长 20000 个字符。
	Body string `json:"body" validate:"max=20000"`
	// Status 是状态：draft 或 published，不传时是 draft。
	Status string `json:"status" validate:"omitempty,oneof=draft published"`
}

// UpdateInput 是整体替换文章的输入，规则同 CreateInput，不传 status 时是 draft。
type UpdateInput struct {
	// Title 是标题，必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Body 是正文，最长 20000 个字符。
	Body string `json:"body" validate:"max=20000"`
	// Status 是状态：draft 或 published，不传时是 draft。
	Status string `json:"status" validate:"omitempty,oneof=draft published"`
}

// ListQuery 是分页列出文章的条件。
type ListQuery struct {
	// Page 是页码，从 1 开始，为 0 时是 1。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Output 是一篇文章。
type Output struct {
	ID        uint64    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListOutput 是一页文章。
type ListOutput struct {
	// Items 是这一页的文章，没有时是空数组。
	Items []Output `json:"items"`
	// Total 是文章总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// newOutput 把 biz.Article 转成 Output。两者字段相同，可以直接转换；
// 以后 biz.Article 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func newOutput(a biz.Article) Output { return Output(a) }

// ArticleService 是文章的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type ArticleService struct {
	uc *biz.ArticleUsecase
}

// NewArticleService 创建 ArticleService。
func NewArticleService(uc *biz.ArticleUsecase) *ArticleService {
	return &ArticleService{uc: uc}
}

// List 按 ID 倒序（新的在前）分页列出文章。
func (s *ArticleService) List(ctx context.Context, q ListQuery) (ListOutput, error) {
	if err := mvalid.Validate(ctx, q); err != nil {
		return ListOutput{}, err
	}
	page, size := cmp.Or(q.Page, defaultPage), cmp.Or(q.Size, defaultSize)
	items, total, err := s.uc.List(ctx, page, size)
	if err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{Items: make([]Output, 0, len(items)), Total: total, Page: page, Size: size}
	for _, a := range items {
		out.Items = append(out.Items, newOutput(a))
	}
	return out, nil
}

// Get 返回 ID 为 id 的文章。
func (s *ArticleService) Get(ctx context.Context, id uint64) (Output, error) {
	a, err := s.uc.Get(ctx, id)
	if err != nil {
		return Output{}, err
	}
	return newOutput(a), nil
}

// Create 新建文章，返回保存后的整篇文章。
func (s *ArticleService) Create(ctx context.Context, in CreateInput) (Output, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	a := biz.Article{Title: in.Title, Body: in.Body, Status: in.Status}
	if err := s.uc.Create(ctx, &a); err != nil {
		return Output{}, err
	}
	return newOutput(a), nil
}

// Update 用 in 整体替换 ID 为 id 的文章，返回修改后的整篇文章。
func (s *ArticleService) Update(ctx context.Context, id uint64, in UpdateInput) (Output, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	a := biz.Article{ID: id, Title: in.Title, Body: in.Body, Status: in.Status}
	if err := s.uc.Update(ctx, &a); err != nil {
		return Output{}, err
	}
	return newOutput(a), nil
}

// Delete 删除 ID 为 id 的文章。
func (s *ArticleService) Delete(ctx context.Context, id uint64) error {
	return s.uc.Delete(ctx, id)
}
