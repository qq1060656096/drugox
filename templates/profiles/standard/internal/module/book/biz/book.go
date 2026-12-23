package biz

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mlang"
	"github.com/qq1060656096/drugox/mvalid"
)

var (
	// ErrNotFound 表示图书不存在。
	ErrNotFound = errors.New("book: not found")
	// ErrOnLoan 表示有册数借出未还，不能删除图书，也不能把册数改得比借出的还少。
	ErrOnLoan = errors.New("book: copies are on loan")
)

// DuplicateError 表示馆内已经有这个 ISBN 的图书，ID 是那本书。登记不会覆盖它。
type DuplicateError struct {
	// ID 是已有图书的 ID。
	ID uint64
	// ISBN 是规范化后的 ISBN。
	ISBN string
}

// Error 返回错误说明。
func (e *DuplicateError) Error() string {
	return fmt.Sprintf("book: isbn %s already registered as book %d", e.ISBN, e.ID)
}

// Book 是馆内的一本书（一个 ISBN），可以有多册。新书用 NewBook 造。
type Book struct {
	// ID 是图书 ID，保存时由 BookRepo 填上。
	ID uint64
	// ISBN 是规范化后的 13 位 ISBN（见 NormalizeISBN），馆内唯一，登记后不能修改。
	ISBN string
	// Title 是书名。
	Title string
	// Copies 是馆藏册数。
	Copies int
	// Available 是可借册数：Copies 减去借出未还的册数，新书等于 Copies（见 NewBook）。
	Available int
	// CreatedAt 是登记时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间（包括借出、还回）。
	UpdatedAt time.Time
}

// NormalizeISBN 去掉 ISBN 里的空格和连字符：978-0-13-235088-4 和 9780132350884 是同一本书。
func NormalizeISBN(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '-' || r == ' ' {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
}

// ValidISBN 报告规范化后的 isbn 是不是合法的 ISBN-13：13 位数字，最后一位校验码正确。
func ValidISBN(isbn string) bool {
	if len(isbn) != 13 {
		return false
	}
	sum := 0
	for i := range 13 {
		c := isbn[i]
		if c < '0' || c > '9' {
			return false
		}
		d := int(c - '0')
		if i%2 == 1 {
			d *= 3
		}
		sum += d
	}
	return sum%10 == 0
}

// BookRepo 是图书的存取接口（接口定义在使用方），data 包实现它：收业务对象 Book、返回 Book。
// 方法名照 Kratos 的仓储：Save、Update、FindByID、List、Delete。按 ID 操作时图书不存在返回 ErrNotFound。
type BookRepo interface {
	// Save 保存新书 b（NewBook 造的），返回保存后的整条记录（填上 ID 和时间），不修改 b；
	// ISBN 已存在时返回 *DuplicateError，不改动已有的书。
	Save(ctx context.Context, b *Book) (*Book, error)
	// SaveIfAbsent 保存新书 b（NewBook 造的），ISBN 已存在时什么都不做，created 为 false。给重复投递的导入消息用。
	SaveIfAbsent(ctx context.Context, b *Book) (created bool, err error)
	// Update 修改书名和册数（b.Copies 为 0 时不改册数），可借册数随册数一起增减，返回修改后的整条记录；
	// 新册数少于借出的册数时返回 ErrOnLoan。
	Update(ctx context.Context, b *Book) (*Book, error)
	// FindByID 返回图书 id。
	FindByID(ctx context.Context, id uint64) (*Book, error)
	// List 按 ID 倒序返回第 page 页的 size 本书，以及总数。
	List(ctx context.Context, page, size int) ([]*Book, int64, error)
	// Delete 删除图书 id；有册数借出未还时返回 ErrOnLoan。
	Delete(ctx context.Context, id uint64) error
}

// RegisterBookParams 是 RegisterBook、RegisterBookIfAbsent 的参数，由 NewBook 整理和校验。
// json 标签名是校验错误里的字段名，和 HTTP 请求体的字段名一致。
type RegisterBookParams struct {
	// ISBN 是 ISBN-13，可以带空格和连字符，保存时去掉。
	ISBN string `json:"isbn" validate:"required"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Copies 是册数，1~1000，为 0 时是 1。
	Copies int `json:"copies" validate:"omitempty,min=1,max=1000"`
}

// UpdateBookParams 是 UpdateBook 的参数：修改一本书的书名和册数，ISBN 不能改。
type UpdateBookParams struct {
	// ID 是要修改的图书 ID。
	ID uint64 `json:"-"`
	// Title 是书名，去掉首尾空白后必填，最长 200 个字符。
	Title string `json:"title" validate:"required,max=200"`
	// Copies 是册数，1~1000，为 0 时不改。
	Copies int `json:"copies" validate:"omitempty,min=1,max=1000"`
}

// ListBookParams 是 ListBook 的参数：分页条件。
type ListBookParams struct {
	// Page 是页码，1~1000000，为 0 时是 1。有上限是为了算偏移量 (Page-1)*Size 时不溢出，
	// 页码太大时溢出成负数，数据库会忽略偏移量，又返回第一页。
	Page int `json:"page" validate:"omitempty,min=1,max=1000000"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// BookPage 是 ListBook 的返回：一页图书。
type BookPage struct {
	// Items 是这一页的图书，按 ID 倒序。
	Items []*Book
	// Total 是图书的总数。
	Total int64
	// Page 是页码，填了默认值之后的。
	Page int
	// Size 是每页条数，填了默认值之后的。
	Size int
}

// NewBook 按 p 造一本要登记的新书：ISBN 去掉空格和连字符（见 NormalizeISBN），书名去掉首尾空白，
// 册数为 0 时是 1，新书全部可借（可借册数等于册数）。返回的书还没有 ID 和时间，由 BookRepo 保存时填上。
// ISBN 必填、书名必填且最长 200 个字符、册数 1~1000、ISBN 是合法的 ISBN-13，
// 不合法时返回 *mvalid.Error，提示语用 ctx 里的语言翻译。
func NewBook(ctx context.Context, p RegisterBookParams) (*Book, error) {
	p.ISBN, p.Title, p.Copies = NormalizeISBN(p.ISBN), strings.TrimSpace(p.Title), cmp.Or(p.Copies, 1)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	if !ValidISBN(p.ISBN) {
		return nil, &mvalid.Error{Fields: []mvalid.FieldError{{
			Field: "isbn", Rule: "isbn13",
			Message: mlang.T(ctx, "ISBN {{.ISBN}} is invalid: use 13 digits with a correct check digit; spaces and hyphens are ignored", map[string]any{"ISBN": p.ISBN}),
		}}}
	}
	return &Book{ISBN: p.ISBN, Title: p.Title, Copies: p.Copies, Available: p.Copies}, nil
}

// BookUsecase 是馆藏的业务规则：登记时用 NewBook 整理、校验，再按 ISBN 去重保存；修改、分页的参数在这里校验、
// 填默认值；修改册数、删除时检查借出的册数（由 BookRepo 在事务里完成）。方法和 service 里调用它的方法同名：
// service 收 Input 的，这里收同名的 Params；service 直接收 id 的，这里也直接收 id。
//
// 校验写在这里，不在 service 里：导入模块（bookimport）的消费者不经过 BookService，
// 直接调用 RegisterBookIfAbsent，也要同样的校验。其他模块通过 book.NewUsecase 拿到它。
type BookUsecase struct {
	repo BookRepo
}

// NewBookUsecase 创建 BookUsecase。
func NewBookUsecase(repo BookRepo) *BookUsecase {
	return &BookUsecase{repo: repo}
}

// RegisterBook 登记一本书：用 NewBook 整理、校验后保存，返回保存后的整条记录。
// ISBN 已登记时返回 *DuplicateError，不覆盖原书。
func (uc *BookUsecase) RegisterBook(ctx context.Context, p RegisterBookParams) (*Book, error) {
	b, err := NewBook(ctx, p)
	if err != nil {
		return nil, err
	}
	return uc.repo.Save(ctx, b)
}

// RegisterBookIfAbsent 登记一本书，ISBN 已登记时什么都不做，created 为 false。导入的消费者用它：
// 同一条消息投递多次也只登记一次。校验同 RegisterBook。
func (uc *BookUsecase) RegisterBookIfAbsent(ctx context.Context, p RegisterBookParams) (created bool, err error) {
	b, err := NewBook(ctx, p)
	if err != nil {
		return false, err
	}
	return uc.repo.SaveIfAbsent(ctx, b)
}

// UpdateBook 修改书名和册数（p.Copies 为 0 时不改册数），返回修改后的图书：书名去掉首尾空白后校验，
// 不合法时返回 *mvalid.Error；新册数少于借出的册数时返回 ErrOnLoan。
func (uc *BookUsecase) UpdateBook(ctx context.Context, p UpdateBookParams) (*Book, error) {
	p.Title = strings.TrimSpace(p.Title)
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	return uc.repo.Update(ctx, &Book{ID: p.ID, Title: p.Title, Copies: p.Copies})
}

// DeleteBook 删除图书 id；有册数借出未还时返回 ErrOnLoan。
func (uc *BookUsecase) DeleteBook(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}

// GetBook 返回图书 id，不存在时返回 ErrNotFound。
func (uc *BookUsecase) GetBook(ctx context.Context, id uint64) (*Book, error) {
	return uc.repo.FindByID(ctx, id)
}

// ListBook 按 ID 倒序返回一页图书和总数：页码为 0 时是 1（从 1 开始），每页条数为 0 时是 20，
// 不合法时返回 *mvalid.Error。
func (uc *BookUsecase) ListBook(ctx context.Context, p ListBookParams) (*BookPage, error) {
	if err := mvalid.Validate(ctx, p); err != nil {
		return nil, err
	}
	page, size := cmp.Or(p.Page, 1), cmp.Or(p.Size, 20)
	items, total, err := uc.repo.List(ctx, page, size)
	if err != nil {
		return nil, err
	}
	return &BookPage{Items: items, Total: total, Page: page, Size: size}, nil
}
