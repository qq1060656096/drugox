// Package service 是馆藏的应用层：各入口共用的输入输出、输入校验，调用 biz.BookRepo。
// 返回的错误：*mvalid.Error（输入不合法）、*biz.DuplicateError（ISBN 已登记）、biz.ErrNotFound、
// biz.ErrOnLoan、bizdb.ErrUnknownTenant（多租户项目里认不出租户），其他错误原样返回。
package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mcache"
	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/data"
)

// RegisterInput 是登记一本书的输入。
type RegisterInput struct {
	// ISBN 是 ISBN-13，可以带空格和连字符，保存时去掉。
	ISBN string `json:"isbn" validate:"required"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Copies 是册数，1~1000，为 0 时是 1。
	Copies int `json:"copies" validate:"omitempty,min=1,max=1000"`
}

// UpdateInput 是修改一本书的输入，ISBN 不能改。
type UpdateInput struct {
	// Title 是书名，必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Copies 是册数，1~1000，为 0 时不改。
	Copies int `json:"copies" validate:"omitempty,min=1,max=1000"`
}

// ListQuery 是分页条件。
type ListQuery struct {
	// Page 是页码，从 1 开始，为 0 时是 1。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Output 是一本书。
type Output struct {
	ID        uint64    `json:"id"`
	ISBN      string    `json:"isbn"`
	Title     string    `json:"title"`
	Copies    int       `json:"copies"`
	Available int       `json:"available"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// ListOutput 是一页图书。
type ListOutput struct {
	Items []Output `json:"items"`
	Total int64    `json:"total"`
	Page  int      `json:"page"`
	Size  int      `json:"size"`
}

// BookService 是馆藏的应用层。
type BookService struct {
	repo biz.BookRepo
}

// New 返回在业务库 db 上存取、用 c 缓存详情的 BookService。
func New(db data.DB, c mcache.Cache) *BookService {
	return &BookService{repo: data.NewBookRepo(db, c)}
}

// Register 登记一本书：ISBN 规范化后校验，已登记时返回 *biz.DuplicateError，不覆盖原书。
func (s *BookService) Register(ctx context.Context, in RegisterInput) (Output, error) {
	b, err := s.validate(ctx, in)
	if err != nil {
		return Output{}, err
	}
	if err := s.repo.Create(ctx, &b); err != nil {
		return Output{}, err
	}
	return Output(b), nil
}

// RegisterIfAbsent 登记一本书，ISBN 已登记时什么都不做，created 为 false。导入的消费者用它：同一条消息投递多次也只登记一次。
func (s *BookService) RegisterIfAbsent(ctx context.Context, in RegisterInput) (created bool, err error) {
	b, err := s.validate(ctx, in)
	if err != nil {
		return false, err
	}
	return s.repo.CreateIfAbsent(ctx, b)
}

// validate 规范化并校验登记的输入，返回要保存的图书。
func (s *BookService) validate(ctx context.Context, in RegisterInput) (biz.Book, error) {
	in.ISBN = biz.NormalizeISBN(in.ISBN)
	in.Title = strings.TrimSpace(in.Title)
	in.Copies = cmp.Or(in.Copies, 1)
	if err := mvalid.Validate(ctx, in); err != nil {
		return biz.Book{}, err
	}
	if !biz.ValidISBN(in.ISBN) {
		return biz.Book{}, &mvalid.Error{Fields: []mvalid.FieldError{{
			Field: "isbn", Rule: "isbn13",
			Message: mlang.T(ctx, "ISBN {{.ISBN}} is invalid: use 13 digits with a correct check digit; spaces and hyphens are ignored", map[string]any{"ISBN": in.ISBN}),
		}}}
	}
	return biz.Book{ISBN: in.ISBN, Title: in.Title, Copies: in.Copies}, nil
}

// List 按 ID 倒序分页列出图书。
func (s *BookService) List(ctx context.Context, q ListQuery) (ListOutput, error) {
	if err := mvalid.Validate(ctx, q); err != nil {
		return ListOutput{}, err
	}
	page, size := cmp.Or(q.Page, 1), cmp.Or(q.Size, 20)
	items, total, err := s.repo.List(ctx, page, size)
	if err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{Items: make([]Output, len(items)), Total: total, Page: page, Size: size}
	for i, b := range items {
		out.Items[i] = Output(b)
	}
	return out, nil
}

// Get 返回图书 id（读缓存）。
func (s *BookService) Get(ctx context.Context, id uint64) (Output, error) {
	b, err := s.repo.Get(ctx, id)
	return Output(b), err
}

// Update 修改书名和册数，返回修改后的图书。
func (s *BookService) Update(ctx context.Context, id uint64, in UpdateInput) (Output, error) {
	in.Title = strings.TrimSpace(in.Title)
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	b := biz.Book{ID: id, Title: in.Title, Copies: in.Copies}
	if err := s.repo.Update(ctx, &b); err != nil {
		return Output{}, err
	}
	return Output(b), nil
}

// Delete 删除图书 id。
func (s *BookService) Delete(ctx context.Context, id uint64) error { return s.repo.Delete(ctx, id) }
