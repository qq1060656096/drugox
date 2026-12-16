// Package service 是本模块的应用层（对应 Kratos 的 service）：定义各入口共用的输入输出类型，
// 校验输入，转成 biz.Ticket 调用 biz.TicketUsecase，再把结果转成输出。不写业务规则，业务规则在 biz。
//
// 它不知道是谁在调用：HTTP、命令行、队列消费者、任务都经过 entry 包调用这里的方法，
// 所以本包不引用 net/http、mhttpx、cobra。返回的错误：
//
//	*mvalid.Error            输入没通过校验，Fields 是每个字段的错误，提示语已用 ctx 里的语言翻译
//	biz.ErrNotFound          记录不存在
//	bizdb.ErrUnknownTenant   多租户项目里 ctx 没有租户，或者这个租户没有业务库
//	其他错误                 原样返回（如数据库故障、新建事件发送失败）
//
// 怎么把它们转成 HTTP 状态码、命令行的错误输出，由 entry 包决定。
//
// 新建记录后发一条新建事件到消息队列，消费者处理它，见 event.go。
package service

import (
	"cmp"
	"context"
	"strings"
	"time"

	"github.com/qq1060656096/drugox/mvalid"

	"github.com/qq1060656096/drugox/templates/project/internal/module/ticket/biz"
)

// 分页的默认值：ListQuery 没指定 Page、Size 时使用。
const (
	defaultPage = 1
	defaultSize = 20
)

// 输入类型的 json 标签名既是 HTTP 请求体的字段名，也是校验错误里的字段名；校验规则写在 validate 标签里。

// Input 是新建和整体替换记录的输入。
type Input struct {
	// Name 是名称，去掉首尾空白后必填，最长 100 个字符。
	Name string `json:"name" validate:"required,max=100"`
	// Description 是描述，最长 2000 个字符。
	Description string `json:"description" validate:"max=2000"`
	// Status 是状态：active 或 inactive，不传时是 active。
	Status string `json:"status" validate:"omitempty,oneof=active inactive"`
}

// ListQuery 是分页列出记录的条件。
type ListQuery struct {
	// Page 是页码，从 1 开始，为 0 时是 1。
	Page int `json:"page" validate:"omitempty,min=1"`
	// Size 是每页条数，1~100，为 0 时是 20。
	Size int `json:"size" validate:"omitempty,min=1,max=100"`
}

// Output 是一条记录。
type Output struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// ListOutput 是一页记录。
type ListOutput struct {
	// Items 是这一页的记录，没有时是空数组。
	Items []Output `json:"items"`
	// Total 是记录总数。
	Total int64 `json:"total"`
	// Page 是页码。
	Page int `json:"page"`
	// Size 是每页条数。
	Size int `json:"size"`
}

// newOutput 把 biz.Ticket 转成 Output。两者字段相同，可以直接转换；
// 以后 biz.Ticket 加了不该给调用方看的字段，这里会编译失败，到时改成逐个字段赋值。
func newOutput(p biz.Ticket) Output { return Output(p) }

// TicketService 是本模块的应用层，在模块的 Boot 里创建，交给 entry 包的各个入口使用。
type TicketService struct {
	uc       *biz.TicketUsecase
	producer Producer // 发送新建事件的生产者，为 nil 时不发送
	topic    string   // 新建事件的 topic
}

// Option 是 NewTicketService 的选项。
type Option func(*TicketService)

// WithEvents 让 Create 在保存记录后用生产者 p 把新建事件发到 topic，见 publishCreated。
// 不用这个选项时不发事件：只测接口的测试就是这样。
func WithEvents(p Producer, topic string) Option {
	return func(s *TicketService) { s.producer, s.topic = p, topic }
}

// NewTicketService 创建 TicketService。
func NewTicketService(uc *biz.TicketUsecase, opts ...Option) *TicketService {
	s := &TicketService{uc: uc}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// List 按 ID 倒序（新的在前）分页列出记录。
func (s *TicketService) List(ctx context.Context, q ListQuery) (ListOutput, error) {
	if err := mvalid.Validate(ctx, q); err != nil {
		return ListOutput{}, err
	}
	page, size := cmp.Or(q.Page, defaultPage), cmp.Or(q.Size, defaultSize)
	items, total, err := s.uc.List(ctx, page, size)
	if err != nil {
		return ListOutput{}, err
	}
	out := ListOutput{Items: make([]Output, 0, len(items)), Total: total, Page: page, Size: size}
	for _, p := range items {
		out.Items = append(out.Items, newOutput(p))
	}
	return out, nil
}

// Get 返回 ID 为 id 的记录。
func (s *TicketService) Get(ctx context.Context, id uint64) (Output, error) {
	p, err := s.uc.Get(ctx, id)
	if err != nil {
		return Output{}, err
	}
	return newOutput(p), nil
}

// Create 新建记录，返回保存后的整条记录；保存后发新建事件。事件发送失败时返回错误，但记录已经保存了，
// 见 publishCreated。
func (s *TicketService) Create(ctx context.Context, in Input) (Output, error) {
	in = normalize(in)
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	p := biz.Ticket{Name: in.Name, Description: in.Description, Status: in.Status}
	if err := s.uc.Create(ctx, &p); err != nil {
		return Output{}, err
	}
	out := newOutput(p)
	if err := s.publishCreated(ctx, out); err != nil {
		return Output{}, err
	}
	return out, nil
}

// Update 用 in 整体替换 ID 为 id 的记录，返回修改后的整条记录。
func (s *TicketService) Update(ctx context.Context, id uint64, in Input) (Output, error) {
	in = normalize(in)
	if err := mvalid.Validate(ctx, in); err != nil {
		return Output{}, err
	}
	p := biz.Ticket{ID: id, Name: in.Name, Description: in.Description, Status: in.Status}
	if err := s.uc.Update(ctx, &p); err != nil {
		return Output{}, err
	}
	return newOutput(p), nil
}

// Delete 删除 ID 为 id 的记录。
func (s *TicketService) Delete(ctx context.Context, id uint64) error {
	return s.uc.Delete(ctx, id)
}

// normalize 去掉名称和描述首尾的空白，只有空白的名称按没填处理。
func normalize(in Input) Input {
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	return in
}
