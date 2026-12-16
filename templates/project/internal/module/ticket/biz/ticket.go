// Package biz 是本模块的业务层：领域对象 Ticket、存取接口 TicketRepo 和业务规则 TicketUsecase。
//
// 它不依赖 HTTP、数据库和缓存：TicketRepo 由 data 包实现，service 包把输入转成 Ticket 后调用 TicketUsecase。
// 单元测试把 TicketRepo 换成 biztest 包里的内存实现。
package biz

import (
	"cmp"
	"context"
	"errors"
	"time"
)

// 记录的状态，写在 Ticket.Status 里。
const (
	// StatusActive 是启用，新建、修改没指定状态时用它。
	StatusActive = "active"
	// StatusInactive 是停用。
	StatusInactive = "inactive"
)

// ErrNotFound 表示记录不存在，TicketRepo 的实现找不到记录时返回它。
var ErrNotFound = errors.New("ticket: not found")

// Ticket 是本模块的一条记录。
type Ticket struct {
	// ID 是记录的唯一标识，新建时由 TicketRepo 填上。
	ID uint64
	// Name 是名称。
	Name string
	// Description 是描述。
	Description string
	// Status 是状态：StatusActive 或 StatusInactive。
	Status string
	// CreatedAt 是创建时间，新建时由 TicketRepo 填上。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间，新建、修改时由 TicketRepo 填上。
	UpdatedAt time.Time
}

// TicketRepo 是 TicketUsecase 需要的存取接口（接口定义在使用方），data 包实现它。找不到记录时返回 ErrNotFound。
type TicketRepo interface {
	// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
	List(ctx context.Context, page, size int) ([]Ticket, int64, error)
	// Get 返回 ID 为 id 的记录。
	Get(ctx context.Context, id uint64) (Ticket, error)
	// Create 保存新记录 p，并填上 p.ID、p.CreatedAt、p.UpdatedAt。
	Create(ctx context.Context, p *Ticket) error
	// Update 按 p.ID 替换名称、描述和状态，并把 p 更新成修改后的整条记录（包括 CreatedAt、UpdatedAt）。
	Update(ctx context.Context, p *Ticket) error
	// Delete 删除 ID 为 id 的记录。
	Delete(ctx context.Context, id uint64) error
}

// TicketUsecase 是本模块的业务规则：新建、修改没指定状态时是启用。
type TicketUsecase struct {
	repo TicketRepo
}

// NewTicketUsecase 创建 TicketUsecase。
func NewTicketUsecase(repo TicketRepo) *TicketUsecase {
	return &TicketUsecase{repo: repo}
}

// List 返回第 page 页（从 1 开始）的 size 条记录，以及记录总数。
func (uc *TicketUsecase) List(ctx context.Context, page, size int) ([]Ticket, int64, error) {
	return uc.repo.List(ctx, page, size)
}

// Get 返回 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *TicketUsecase) Get(ctx context.Context, id uint64) (Ticket, error) {
	return uc.repo.Get(ctx, id)
}

// Create 新建记录 p，没指定状态时是启用；成功后 p 里是保存后的整条记录。
func (uc *TicketUsecase) Create(ctx context.Context, p *Ticket) error {
	p.Status = cmp.Or(p.Status, StatusActive)
	return uc.repo.Create(ctx, p)
}

// Update 用 p 整体替换 ID 为 p.ID 的记录的名称、描述和状态，没指定状态时是启用；
// 成功后 p 里是修改后的整条记录。记录不存在时返回 ErrNotFound。
func (uc *TicketUsecase) Update(ctx context.Context, p *Ticket) error {
	p.Status = cmp.Or(p.Status, StatusActive)
	return uc.repo.Update(ctx, p)
}

// Delete 删除 ID 为 id 的记录，不存在时返回 ErrNotFound。
func (uc *TicketUsecase) Delete(ctx context.Context, id uint64) error {
	return uc.repo.Delete(ctx, id)
}
