// Package service 定义图书入口共用的输入输出，分开校验提交批次和消费单条消息。
package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/queue/internal/module/book/biz"
)

// ImportInput 是批量导入中的一项，逐本校验留给消费者。
type ImportInput struct {
	// ISBN 是带或不带分隔符的 ISBN-13。
	ISBN string `json:"isbn" validate:"required,isbn13"`
	// Title 是书名，去掉首尾空白后最多 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
}

// ImportOutput 是提交结果，不代表实际入库数量。
type ImportOutput struct {
	// Accepted 是已写入队列的消息数，包含后续会去重或进入死信的消息。
	Accepted int `json:"accepted"`
}

// UpdateInput 只允许更新书名，不改变用来去重的 ISBN。
type UpdateInput struct {
	// Title 是新书名。
	Title string `json:"title" validate:"required,max=200"`
}

// ListQuery 是分页条件，默认第 1 页、每页 20 本。
type ListQuery struct {
	// Page 从 1 开始。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，最多 100 本。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Output 是已入库的图书。
type Output struct {
	// ID 是图书主键。
	ID uint64 `json:"id"`
	// ISBN 是规范化后的书号。
	ISBN string `json:"isbn"`
	// Title 是书名。
	Title string `json:"title"`
	// CreatedAt 是首次入库时间。
	CreatedAt time.Time `json:"created_at"`
	// UpdatedAt 是最后修改时间。
	UpdatedAt time.Time `json:"updated_at"`
}

// ListOutput 是一页图书和分页信息。
type ListOutput struct {
	// Items 是当前页的图书，空页返回空数组。
	Items []Output `json:"items"`
	// Total 是图书总数。
	Total int64 `json:"total"`
	// Page 是当前页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// BookService 为 HTTP、命令行和消费者提供图书服务。
type BookService struct{ uc *biz.BookUsecase }

// NewBookService 创建图书服务。
func NewBookService(uc *biz.BookUsecase) *BookService { return &BookService{uc: uc} }

// Import 只校验批次大小，不用 dive 逐项校验，避免单本错误阻塞整批。
func (s *BookService) Import(ctx context.Context, in []ImportInput) (ImportOutput, error) {
	batch := struct {
		Books []ImportInput `json:"books" validate:"min=1,max=100"`
	}{Books: in}
	if err := mvalid.Validate(ctx, batch); err != nil {
		return ImportOutput{}, err
	}
	items := make([]biz.ImportItem, len(in))
	for i, book := range in {
		items[i] = biz.ImportItem{ISBN: biz.NormalizeISBN(book.ISBN), Title: book.Title}
	}
	if err := s.uc.Import(ctx, items); err != nil {
		return ImportOutput{}, err
	}
	return ImportOutput{Accepted: len(items)}, nil
}

// Save 由消费者逐条调用，校验书号及书名后幂等写入。
func (s *BookService) Save(ctx context.Context, in ImportInput) error {
	in.ISBN = biz.NormalizeISBN(in.ISBN)
	in.Title = strings.TrimSpace(in.Title)
	if err := mvalid.Validate(ctx, in); err != nil {
		return err
	}
	return s.uc.Save(ctx, biz.ImportItem(in))
}

// List 按 ID 倒序列出已入库的图书。
func (s *BookService) List(ctx context.Context, q ListQuery) (ListOutput, error) {
	if err := mvalid.Validate(ctx, q); err != nil {
		return ListOutput{}, err
	}
	page, size := cmp.Or(q.Page, 1), cmp.Or(q.Size, 20)
	items, total, err := s.uc.List(ctx, page, size)
	if err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{Items: make([]Output, len(items)), Total: total, Page: page, Size: size}
	for i, b := range items {
		out.Items[i] = Output(b)
	}
	return out, nil
}

// Get 读取指定图书。
func (s *BookService) Get(ctx context.Context, id uint64) (Output, error) {
	b, err := s.uc.Get(ctx, id)
	return Output(b), err
}

// Update 修改书名，返回更新后的图书。
func (s *BookService) Update(ctx context.Context, id uint64, in UpdateInput) (Output, error) {
	in.Title = strings.TrimSpace(in.Title)
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	b := biz.Book{ID: id, Title: in.Title}
	if err := s.uc.Update(ctx, &b); err != nil {
		return Output{}, err
	}
	return Output(b), nil
}

// Delete 删除图书。
func (s *BookService) Delete(ctx context.Context, id uint64) error { return s.uc.Delete(ctx, id) }
