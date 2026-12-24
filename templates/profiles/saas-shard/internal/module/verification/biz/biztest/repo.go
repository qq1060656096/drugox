package biztest

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/verification/biz"
)

// ErrStorage 是 Repo 在 FailOn 指定的操作上返回的错误，模拟数据库故障。
var ErrStorage = errors.New("storage unavailable")

// Repo 是内存里的 biz.CodeRepo，可以并发使用。
type Repo struct {
	// FailOn 是要模拟故障的操作：save、find、take、return，这个操作返回 ErrStorage；为空时都正常执行。
	FailOn string

	mu    sync.Mutex
	items []biz.Code // 下标加一就是 ID
}

var _ biz.CodeRepo = (*Repo)(nil)

// NewRepo 创建空的 Repo。
func NewRepo() *Repo {
	return &Repo{}
}

// Save 保存 c 的副本，填上 ID 后返回（ID 从 1 开始）。
func (r *Repo) Save(_ context.Context, c *biz.Code) (*biz.Code, error) {
	if r.FailOn == "save" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	saved := *c
	saved.ID = uint64(len(r.items) + 1)
	r.items = append(r.items, saved)
	return &saved, nil
}

// FindLatestByContact 返回号 contact 最新的一条的副本，不分用途；一条都没有返回 biz.ErrNotFound。
func (r *Repo) FindLatestByContact(_ context.Context, contact string) (*biz.Code, error) {
	return r.latest(func(c biz.Code) bool { return c.Contact == contact })
}

// FindLatestByPurpose 返回号 contact、用途 purpose 最新的一条的副本；一条都没有返回 biz.ErrNotFound。
func (r *Repo) FindLatestByPurpose(_ context.Context, contact string, purpose int8) (*biz.Code, error) {
	return r.latest(func(c biz.Code) bool { return c.Contact == contact && c.Purpose == purpose })
}

// latest 返回满足 match 的最新的一条的副本。
func (r *Repo) latest(match func(biz.Code) bool) (*biz.Code, error) {
	if r.FailOn == "find" {
		return nil, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range slices.Backward(r.items) {
		if match(c) {
			return &c, nil
		}
	}
	return nil, biz.ErrNotFound
}

// TakeAttempt 在验证码 id 没用掉、错的次数小于 maxFails 时把错的次数加一。
func (r *Repo) TakeAttempt(_ context.Context, id uint64, maxFails int) (bool, error) {
	if r.FailOn == "take" {
		return false, ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.item(id)
	if c == nil || c.UsedAt != nil || c.FailCount >= maxFails {
		return false, nil
	}
	c.FailCount++
	return true, nil
}

// ReturnAttempt 把验证码 id 错的次数减一，不会减到 0 以下。
func (r *Repo) ReturnAttempt(_ context.Context, id uint64) error {
	if r.FailOn == "return" {
		return ErrStorage
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.item(id); c != nil && c.FailCount > 0 {
		c.FailCount--
	}
	return nil
}

// All 返回存着的所有验证码的副本，按 ID 从小到大。
func (r *Repo) All() []biz.Code {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.items)
}

// MarkUsed 把验证码 id 标成在 at 用掉，顶替正式代码里 txn 包的 Consume；没有这一条时什么都不做。
func (r *Repo) MarkUsed(id uint64, at time.Time) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.item(id); c != nil {
		c.UsedAt = &at
	}
}

// item 返回验证码 id 在 items 里的指针，没有时返回 nil。调用时要拿着 mu。
func (r *Repo) item(id uint64) *biz.Code {
	if id == 0 || id > uint64(len(r.items)) {
		return nil
	}
	return &r.items[id-1]
}
