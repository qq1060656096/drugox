package service

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	bookbiz "github.com/qq1060656096/drugox/templates/profiles/queue/internal/module/book/biz"
)

// Item 是一批里的一本书，也是消息的内容（JSON）。提交时不逐本校验：一本有问题不影响其他的，由消费者处理。
type Item struct {
	ISBN   string `json:"isbn"`
	Title  string `json:"title"`
	Copies int    `json:"copies,omitempty"`
}

// ImportBooksInput 是 ImportBooks 的输入：一批图书，1~100 本。本模块没有 biz 层，批次大小在 ImportBooks 里校验，
// 所以它带 validate 标签；图书本身由 book 模块的 biz 校验。
type ImportBooksInput struct {
	Books []Item `json:"books" validate:"min=1,max=100"`
}

// ImportBooksOutput 是 ImportBooks 的输出：发到队列的消息数，不是入库的数量。
type ImportBooksOutput struct {
	Accepted int `json:"accepted"`
}

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// BookImportService 是导入的应用层，在模块的 Boot 里创建，交给 entry 包的 HTTP 接口和消费者使用。
type BookImportService struct {
	books    *bookbiz.BookUsecase
	producer Producer
	topic    string
}

// NewBookImportService 返回用 book 模块的 books 登记、用生产者 p 发到 topic 的 BookImportService。
func NewBookImportService(books *bookbiz.BookUsecase, p Producer, topic string) *BookImportService {
	return &BookImportService{books: books, producer: p, topic: topic}
}

// ImportBooks 把输入里的图书每本一条消息同步发到队列，key 是规范化的 ISBN：同一本书的消息在同一个分区里按顺序处理。
// 只校验批次大小（1~100 本）。返回时消息已经持久化在队列里。
func (s *BookImportService) ImportBooks(ctx context.Context, in *ImportBooksInput) (*ImportBooksOutput, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return nil, err
	}
	msgs := make([]mqueue.Message, len(in.Books))
	for i, it := range in.Books {
		value, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		msgs[i] = mqueue.Message{Key: bookbiz.NormalizeISBN(it.ISBN), Value: value}
	}
	if _, err := s.producer.Send(ctx, s.topic, msgs...); err != nil {
		return nil, fmt.Errorf("bookimport: send: %w", err)
	}
	return &ImportBooksOutput{Accepted: len(msgs)}, nil
}

// HandleBookImport 处理一条导入消息里的图书 it：拼成 bookbiz.RegisterBookParams 交给
// bookbiz.BookUsecase.RegisterBookIfAbsent，由它校验后按 ISBN 登记，
// 已登记的什么都不做（重复投递也一样）。消费者（entry.Consumer）把消息解码后调用它。
// 图书不合法时返回 *mvalid.Error，由 entry 转成直接进死信；
// 数据库故障原样返回，由队列按配置重试。
func (s *BookImportService) HandleBookImport(ctx context.Context, it *Item) error {
	_, err := s.books.RegisterBookIfAbsent(ctx, bookbiz.RegisterBookParams{ISBN: it.ISBN, Title: it.Title, Copies: it.Copies})
	return err
}
