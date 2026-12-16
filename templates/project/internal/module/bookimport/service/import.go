// Package service 是导入的应用层（对应 Kratos 的 service）：ImportBooks 把一批图书发到队列，
// HandleBookImport 处理一条导入消息，用 book 模块的 biz.BookUsecase 校验和登记。本模块没有自己的表，没有 biz、data 层。
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/qq1060656096/drugox/mqueue"
	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/infra/bizdb"
	bookbiz "github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
)

// Item 是一批里的一本书，也是消息的内容（JSON）。提交时不逐本校验：一本有问题不影响其他的，由消费者处理。
type Item struct {
	ISBN   string `json:"isbn"`
	Title  string `json:"title"`
	Copies int    `json:"copies,omitempty"`
}

// ImportBooksRequest 是 ImportBooks 的请求：一批图书，1~100 本。
type ImportBooksRequest struct {
	Books []Item `json:"books" validate:"min=1,max=100"`
}

// ImportBooksReply 是 ImportBooks 的返回：发到队列的消息数，不是入库的数量。
type ImportBooksReply struct {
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

// ImportBooks 把请求里的图书每本一条消息同步发到队列，key 是规范化的 ISBN：同一本书的消息在同一个分区里按顺序处理。
// 只校验批次大小（1~100 本）。返回时消息已经持久化在队列里。
func (s *BookImportService) ImportBooks(ctx context.Context, req *ImportBooksRequest) (*ImportBooksReply, error) {
	if err := mvalid.Validate(ctx, req); err != nil {
		return nil, err
	}
	msgs := make([]mqueue.Message, len(req.Books))
	for i, it := range req.Books {
		value, err := json.Marshal(it)
		if err != nil {
			return nil, err
		}
		msgs[i] = mqueue.Message{Key: bookbiz.NormalizeISBN(it.ISBN), Value: value}
	}
	if _, err := s.producer.Send(ctx, s.topic, msgs...); err != nil {
		return nil, fmt.Errorf("bookimport: send: %w", err)
	}
	return &ImportBooksReply{Accepted: len(msgs)}, nil
}

// HandleBookImport 处理一条导入消息：校验后按 ISBN 登记（bookbiz.BookUsecase.RegisterBookIfAbsent），
// 已登记的什么都不做（重复投递也一样）。内容或数据不合法、租户不存在时返回 mqueue.Permanent，不再重试，
// 直接进死信，错误里写明原因；数据库故障原样返回，由队列按配置重试。
func (s *BookImportService) HandleBookImport(ctx context.Context, msg mqueue.TopicMessage) error {
	var it Item
	if err := json.Unmarshal(msg.Value, &it); err != nil {
		return mqueue.Permanent(fmt.Errorf("bookimport: decode message: %w", err))
	}
	_, err := s.books.RegisterBookIfAbsent(ctx, &bookbiz.Book{ISBN: it.ISBN, Title: it.Title, Copies: it.Copies})
	if ve, ok := errors.AsType[*mvalid.Error](err); ok {
		msgs := make([]string, len(ve.Fields))
		for i, f := range ve.Fields {
			msgs[i] = f.Message
		}
		return mqueue.Permanent(fmt.Errorf("bookimport: invalid book %q: %s", it.ISBN, strings.Join(msgs, "; ")))
	}
	if errors.Is(err, bizdb.ErrUnknownTenant) {
		return mqueue.Permanent(err)
	}
	return err
}
