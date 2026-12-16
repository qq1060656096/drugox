// Package service 是馆藏的应用层（对应 Kratos 的 service）：各入口共用的请求和返回类型，调用 biz.BookUsecase。
// 命名照 Kratos 用 proto 生成的服务：方法是动词加实体名，如 RegisterBook，收 *RegisterBookRequest、
// 返回 *RegisterBookReply；嵌入的 Book 在 JSON 里平铺。
//
// 修改和分页的请求在这里校验；登记的规范化和校验在 biz.BookUsecase 里，导入模块也用它。
// 返回的错误：*mvalid.Error（请求不合法）、*biz.DuplicateError（ISBN 已登记）、biz.ErrNotFound、
// biz.ErrOnLoan、bizdb.ErrUnknownTenant（分租户时认不出租户），其他错误原样返回。
package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
)

// RegisterBookRequest 是 RegisterBook 的请求，由 biz.BookUsecase.RegisterBook 规范化和校验。
type RegisterBookRequest struct {
	// ISBN 是 ISBN-13，可以带空格和连字符，保存时去掉。
	ISBN string `json:"isbn"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title"`
	// Copies 是册数，1~1000，为 0 时是 1。
	Copies int `json:"copies"`
}

// UpdateBookRequest 是 UpdateBook 的请求：修改一本书的书名和册数，ISBN 不能改。
type UpdateBookRequest struct {
	// ID 是要修改的图书 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Title 是书名，必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Copies 是册数，1~1000，为 0 时不改。
	Copies int `json:"copies" validate:"omitempty,min=1,max=1000"`
}

// DeleteBookRequest 是 DeleteBook 的请求。
type DeleteBookRequest struct {
	// ID 是要删除的图书 ID。
	ID uint64 `json:"id"`
}

// GetBookRequest 是 GetBook 的请求。
type GetBookRequest struct {
	// ID 是要读取的图书 ID。
	ID uint64 `json:"id"`
}

// ListBookRequest 是 ListBook 的请求：分页条件。
type ListBookRequest struct {
	// Page 是页码，从 1 开始，为 0 时是 1。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Book 是返回给调用方的一本书，RegisterBookReply、UpdateBookReply、GetBookReply 里都是它。
type Book struct {
	ID        uint64    `json:"id"`
	ISBN      string    `json:"isbn"`
	Title     string    `json:"title"`
	Copies    int       `json:"copies"`
	Available int       `json:"available"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// RegisterBookReply 是 RegisterBook 的返回：登记后的图书。
type RegisterBookReply struct {
	Book
}

// UpdateBookReply 是 UpdateBook 的返回：修改后的图书。
type UpdateBookReply struct {
	Book
}

// DeleteBookReply 是 DeleteBook 的返回，没有内容。
type DeleteBookReply struct{}

// GetBookReply 是 GetBook 的返回：一本书。
type GetBookReply struct {
	Book
}

// ListBookReply 是 ListBook 的返回：一页图书。
type ListBookReply struct {
	Items []Book `json:"items"`
	Total int64  `json:"total"`
	Page  int    `json:"page"`
	Size  int    `json:"size"`
}

// toBook 把 biz.Book 转成 Book。两者字段相同，可以直接转换。
func toBook(b *biz.Book) Book { return Book(*b) }

// BookService 是馆藏的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type BookService struct {
	uc *biz.BookUsecase
}

// NewBookService 创建 BookService。
func NewBookService(uc *biz.BookUsecase) *BookService {
	return &BookService{uc: uc}
}

// RegisterBook 登记一本书：ISBN 规范化后校验，已登记时返回 *biz.DuplicateError，不覆盖原书。
func (s *BookService) RegisterBook(ctx context.Context, req *RegisterBookRequest) (*RegisterBookReply, error) {
	b, err := s.uc.RegisterBook(ctx, &biz.Book{ISBN: req.ISBN, Title: req.Title, Copies: req.Copies})
	if err != nil {
		return nil, err
	}
	return &RegisterBookReply{Book: toBook(b)}, nil
}

// UpdateBook 修改书名和册数，返回修改后的图书。
func (s *BookService) UpdateBook(ctx context.Context, req *UpdateBookRequest) (*UpdateBookReply, error) {
	in := *req // 不修改调用方的请求
	in.Title = strings.TrimSpace(in.Title)
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	b, err := s.uc.UpdateBook(ctx, &biz.Book{ID: in.ID, Title: in.Title, Copies: in.Copies})
	if err != nil {
		return nil, err
	}
	return &UpdateBookReply{Book: toBook(b)}, nil
}

// DeleteBook 删除一本书。
func (s *BookService) DeleteBook(ctx context.Context, req *DeleteBookRequest) (*DeleteBookReply, error) {
	if err := s.uc.DeleteBook(ctx, req.ID); err != nil {
		return nil, err
	}
	return &DeleteBookReply{}, nil
}

// GetBook 返回一本书（读缓存）。
func (s *BookService) GetBook(ctx context.Context, req *GetBookRequest) (*GetBookReply, error) {
	b, err := s.uc.GetBook(ctx, req.ID)
	if err != nil {
		return nil, err
	}
	return &GetBookReply{Book: toBook(b)}, nil
}

// ListBook 按 ID 倒序分页列出图书。
func (s *BookService) ListBook(ctx context.Context, req *ListBookRequest) (*ListBookReply, error) {
	if err := mvalid.Validate(ctx, req); err != nil {
		return nil, err
	}
	page, size := cmp.Or(req.Page, 1), cmp.Or(req.Size, 20)
	items, total, err := s.uc.ListBook(ctx, page, size)
	if err != nil {
		return nil, err
	}
	reply := &ListBookReply{Items: make([]Book, len(items)), Total: total, Page: page, Size: size}
	for i, b := range items {
		reply.Items[i] = toBook(b)
	}
	return reply, nil
}
