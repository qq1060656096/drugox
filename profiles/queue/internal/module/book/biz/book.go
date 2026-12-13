// Package biz 定义图书、批量发送与按 ISBN 去重的存取契约，不依赖具体队列或数据库。
package biz

import (
	"context"
	"errors"
	"strings"
	"time"
)

// ErrNotFound 表示指定的图书不存在。
var ErrNotFound = errors.New("book: not found")

// Book 是已入库的图书。
type Book struct {
	// ID 是图书的主键。
	ID uint64
	// ISBN 是去掉分隔符的 ISBN-13，入库后不可修改。
	ISBN string
	// Title 是书名。
	Title string
	// CreatedAt 是首次入库时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间。
	UpdatedAt time.Time
}

// ImportItem 是一次导入中的一本书，发送时还没有数据库 ID。
type ImportItem struct {
	// ISBN 是图书标识，也是投递时的分区键。
	ISBN string `json:"isbn"`
	// Title 是待导入的书名。
	Title string `json:"title"`
}

// NormalizeISBN 去掉 ISBN 的空格和连字符，使同一本书使用相同的分区键和去重键。
func NormalizeISBN(s string) string {
	return strings.ReplaceAll(strings.ReplaceAll(s, "-", ""), " ", "")
}

// ImportQueue 只负责批量发送，不在发送端写业务库。
type ImportQueue interface {
	// Publish 同步发送整批图书，返回成功表示消息已持久化。
	Publish(context.Context, []ImportItem) error
}

// BookRepo 是图书存取接口，按 ID 操作时找不到记录返回 ErrNotFound。
type BookRepo interface {
	// InsertIfAbsent 仅插入尚不存在的 ISBN；重复投递成功返回，不能覆盖书名。
	InsertIfAbsent(context.Context, ImportItem) error
	// List 按 ID 倒序分页并返回总数。
	List(ctx context.Context, page, size int) ([]Book, int64, error)
	// Get 按 ID 查询图书。
	Get(ctx context.Context, id uint64) (Book, error)
	// Update 只修改书名并回填完整记录。
	Update(context.Context, *Book) error
	// Delete 删除指定图书。
	Delete(ctx context.Context, id uint64) error
}

// BookUsecase 区分提交导入与消费入库，读写操作只访问业务库。
type BookUsecase struct {
	repo  BookRepo
	queue ImportQueue
}

// NewBookUsecase 创建图书用例。
func NewBookUsecase(repo BookRepo, queue ImportQueue) *BookUsecase {
	return &BookUsecase{repo: repo, queue: queue}
}

// Import 一次提交一批图书，不等待消费结果。
func (uc *BookUsecase) Import(ctx context.Context, items []ImportItem) error {
	return uc.queue.Publish(ctx, items)
}

// Save 将消费者已校验的图书按 ISBN 幂等入库。
func (uc *BookUsecase) Save(ctx context.Context, item ImportItem) error {
	return uc.repo.InsertIfAbsent(ctx, item)
}

// List 按页列出已入库的图书。
func (uc *BookUsecase) List(ctx context.Context, page, size int) ([]Book, int64, error) {
	return uc.repo.List(ctx, page, size)
}

// Get 按 ID 查询图书。
func (uc *BookUsecase) Get(ctx context.Context, id uint64) (Book, error) {
	return uc.repo.Get(ctx, id)
}

// Update 更新书名，ISBN 始终保持不变。
func (uc *BookUsecase) Update(ctx context.Context, b *Book) error {
	return uc.repo.Update(ctx, b)
}

// Delete 删除图书，删除后可重新导入该 ISBN。
func (uc *BookUsecase) Delete(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}
