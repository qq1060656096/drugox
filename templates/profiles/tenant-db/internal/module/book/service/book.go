package service

import (
	"context"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/tenant-db/internal/module/book/biz"
)

// RegisterBookInput 是 RegisterBook 的输入，由 biz.NewBook 整理和校验。
type RegisterBookInput struct {
	// ISBN 是 ISBN-13，可以带空格和连字符，保存时去掉。
	ISBN string `json:"isbn"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title"`
	// Copies 是册数，1~1000，为 0 时是 1。
	Copies int `json:"copies"`
}

// UpdateBookInput 是 UpdateBook 的输入：修改一本书的书名和册数，ISBN 不能改。由 biz.BookUsecase.UpdateBook 校验。
type UpdateBookInput struct {
	// ID 是要修改的图书 ID。HTTP 接口取自路径，不读请求体里的。
	ID uint64 `json:"-"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title"`
	// Copies 是册数，1~1000，为 0 时不改。
	Copies int `json:"copies"`
}

// ListBookInput 是 ListBook 的输入：分页条件。由 biz.BookUsecase.ListBook 校验、填默认值。
type ListBookInput struct {
	// Page 是页码，1~1000000，为 0 时是 1。
	Page int `json:"page"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size"`
}

// BookOutput 是返回给调用方的一本书，RegisterBook、UpdateBook、GetBook 都返回它。
type BookOutput struct {
	ID        uint64    `json:"id"`
	ISBN      string    `json:"isbn"`
	Title     string    `json:"title"`
	Copies    int       `json:"copies"`
	Available int       `json:"available"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListBookOutput 是 ListBook 的输出：一页图书。
type ListBookOutput struct {
	Items []BookOutput `json:"items"`
	Total int64        `json:"total"`
	Page  int          `json:"page"`
	Size  int          `json:"size"`
}

// toBookOutput 把 biz.Book 转成 BookOutput。两者字段相同，可以直接转换。
func toBookOutput(b *biz.Book) BookOutput { return BookOutput(*b) }

// BookService 是馆藏的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type BookService struct {
	tenancy idb.Tenancy
	uc      *biz.BookUsecase
}

// NewBookService 创建 BookService。
func NewBookService(uc *biz.BookUsecase, tenancy idb.Tenancy) *BookService {
	return &BookService{tenancy: tenancy, uc: uc}
}

// RegisterBook 登记一本书，返回登记后的图书；ISBN 已登记时返回 *biz.DuplicateError，不覆盖原书。
func (s *BookService) RegisterBook(ctx context.Context, in *RegisterBookInput) (*BookOutput, error) {
	var b *biz.Book
	err := s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		b, err = s.uc.RegisterBook(txCtx, biz.RegisterBookParams{ISBN: in.ISBN, Title: in.Title, Copies: in.Copies})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toBookOutput(b)
	return &out, nil
}

// UpdateBook 修改书名和册数，返回修改后的图书。
func (s *BookService) UpdateBook(ctx context.Context, in *UpdateBookInput) (*BookOutput, error) {
	var b *biz.Book
	err := s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		var err error
		b, err = s.uc.UpdateBook(txCtx, biz.UpdateBookParams{ID: in.ID, Title: in.Title, Copies: in.Copies})
		return err
	})
	if err != nil {
		return nil, err
	}
	out := toBookOutput(b)
	return &out, nil
}

// DeleteBook 删除图书 id。
func (s *BookService) DeleteBook(ctx context.Context, id uint64) error {
	return s.tenancy.Transaction(ctx, func(txCtx context.Context) error {
		return s.uc.DeleteBook(txCtx, id)
	})
}

// GetBook 返回图书 id。
func (s *BookService) GetBook(ctx context.Context, id uint64) (*BookOutput, error) {
	b, err := s.uc.GetBook(ctx, id)
	if err != nil {
		return nil, err
	}
	out := toBookOutput(b)
	return &out, nil
}

// ListBook 按 ID 倒序分页列出图书，输出里的页码和每页条数是填了默认值之后的。
func (s *BookService) ListBook(ctx context.Context, in *ListBookInput) (*ListBookOutput, error) {
	page, err := s.uc.ListBook(ctx, biz.ListBookParams{Page: in.Page, Size: in.Size})
	if err != nil {
		return nil, err
	}
	out := &ListBookOutput{Items: make([]BookOutput, len(page.Items)), Total: page.Total, Page: page.Page, Size: page.Size}
	for i, b := range page.Items {
		out.Items[i] = toBookOutput(b)
	}
	return out, nil
}
