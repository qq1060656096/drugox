// Package service 是导入的应用层：Submit 把一批图书发到队列，Handle 处理一条导入消息。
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
	"github.com/qq1060656096/drugox/templates/project/internal/module/book/biz"
	bookservice "github.com/qq1060656096/drugox/templates/project/internal/module/book/service"
)

// Item 是一批里的一本书，也是消息的内容（JSON）。提交时不逐本校验：一本有问题不影响其他的，由消费者处理。
type Item struct {
	ISBN   string `json:"isbn"`
	Title  string `json:"title"`
	Copies int    `json:"copies,omitempty"`
}

// SubmitOutput 是提交的结果：发到队列的消息数，不是入库的数量。
type SubmitOutput struct {
	Accepted int `json:"accepted"`
}

// Producer 是发送消息用的生产者，正式运行时是 *mqueue.Producer。
type Producer interface {
	Send(ctx context.Context, topic string, msgs ...mqueue.Message) ([]mqueue.SendResult, error)
}

// Importer 是导入的应用层。
type Importer struct {
	books    *bookservice.BookService
	producer Producer
	topic    string
}

// New 返回用 books 登记、用生产者 p 发到 topic 的 Importer。
func New(books *bookservice.BookService, p Producer, topic string) *Importer {
	return &Importer{books: books, producer: p, topic: topic}
}

// Submit 把 items 每本一条消息同步发到队列，key 是规范化的 ISBN：同一本书的消息在同一个分区里按顺序处理。
// 只校验批次大小（1~100 本）。返回时消息已经持久化在队列里。
func (s *Importer) Submit(ctx context.Context, items []Item) (SubmitOutput, error) {
	batch := struct {
		Books []Item `json:"books" validate:"min=1,max=100"`
	}{Books: items}
	if err := mvalid.Validate(ctx, batch); err != nil {
		return SubmitOutput{}, err
	}
	msgs := make([]mqueue.Message, len(items))
	for i, it := range items {
		value, err := json.Marshal(it)
		if err != nil {
			return SubmitOutput{}, err
		}
		msgs[i] = mqueue.Message{Key: biz.NormalizeISBN(it.ISBN), Value: value}
	}
	if _, err := s.producer.Send(ctx, s.topic, msgs...); err != nil {
		return SubmitOutput{}, fmt.Errorf("bookimport: send: %w", err)
	}
	return SubmitOutput{Accepted: len(msgs)}, nil
}

// Handle 处理一条导入消息：校验后按 ISBN 登记，已登记的什么都不做（重复投递也一样）。
// 内容或数据不合法、租户不存在时返回 mqueue.Permanent，不再重试，直接进死信，错误里写明原因；
// 数据库故障原样返回，由队列按配置重试。
func (s *Importer) Handle(ctx context.Context, msg mqueue.TopicMessage) error {
	var it Item
	if err := json.Unmarshal(msg.Value, &it); err != nil {
		return mqueue.Permanent(fmt.Errorf("bookimport: decode message: %w", err))
	}
	_, err := s.books.RegisterIfAbsent(ctx, bookservice.RegisterInput{ISBN: it.ISBN, Title: it.Title, Copies: it.Copies})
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
