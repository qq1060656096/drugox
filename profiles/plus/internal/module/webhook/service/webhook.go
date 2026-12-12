// Package service 是 webhook 模块的应用层：定义各入口共用的输入输出类型，校验输入，
// 转成 biz.Event 调用 biz.WebhookUsecase，再把结果转成输出。
//
// 它不知道是谁在调用：HTTP 接口和队列的消费者都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra、mqueue。返回的错误：
//
//	*mvalid.Error        输入没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrInvalidBody   事件的内容不是合法的 JSON
//	其他错误             原样返回（如队列故障）
package service

import (
	"context"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/profiles/plus/internal/module/webhook/biz"
)

// ReceiveInput 是收到一个 webhook 的输入。请求体是否为空、有多大由入口检查，这里原样接收。
type ReceiveInput struct {
	// Source 是来源，如 github，必填，最长 64 个字符。
	Source string `json:"source" validate:"required,max=64"`
	// Body 是原样的请求体。
	Body []byte `json:"-"`
}

// ReceiveOutput 是事件写进队列的位置。
type ReceiveOutput struct {
	// Partition 是写到的分区。
	Partition int `json:"partition"`
	// Position 是在分区里的位置，和 queue dead-letter show 等命令里的位置一样。
	Position string `json:"position"`
}

// ProcessInput 是从队列里取出的一个事件。
type ProcessInput struct {
	// Source 是来源。
	Source string
	// Body 是原样的请求体。
	Body []byte
}

// WebhookService 是 webhook 的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type WebhookService struct {
	uc *biz.WebhookUsecase
}

// NewWebhookService 创建 WebhookService。
func NewWebhookService(uc *biz.WebhookUsecase) *WebhookService {
	return &WebhookService{uc: uc}
}

// Receive 校验来源，把事件写进队列，返回写到的位置。
func (s *WebhookService) Receive(ctx context.Context, in ReceiveInput) (ReceiveOutput, error) {
	if err := mvalid.Validate(ctx, in); err != nil {
		return ReceiveOutput{}, err
	}
	r, err := s.uc.Receive(ctx, biz.Event{Source: in.Source, Body: in.Body})
	if err != nil {
		return ReceiveOutput{}, err
	}
	return ReceiveOutput{Partition: r.Partition, Position: r.Position}, nil
}

// Process 处理队列里的一个事件。内容不是合法的 JSON 时返回 biz.ErrInvalidBody。
func (s *WebhookService) Process(ctx context.Context, in ProcessInput) error {
	return s.uc.Process(ctx, biz.Event{Source: in.Source, Body: in.Body})
}
