package biz

import (
	"context"
	"errors"
	"strings"
	"time"
)

// 租户的状态，写在 Tenant.Status 里，和表 tenant 的 status 列存的值一样。
const (
	// StatusEnabled 是启用。
	StatusEnabled int8 = 1
	// StatusDisabled 是停用。
	StatusDisabled int8 = 2
)

var (
	// ErrNotFound 表示找不到租户：没有这个编号或者这个 ID。TenantRepo 的实现找不到时返回它。
	ErrNotFound = errors.New("tenants: not found")
	// ErrDisabled 表示租户停用了，Tenant.Usable 返回它。
	ErrDisabled = errors.New("tenants: disabled")
	// ErrExpired 表示租户到期了，Tenant.Usable 返回它。
	ErrExpired = errors.New("tenants: expired")
)

// Tenant 是一家租户，也就是一个客户公司。
type Tenant struct {
	// ID 是租户 ID，数据库自增。
	ID uint64
	// Code 是租户编号：对外用，全平台不重复，存大写（见 NormalizeCode），如 GS000001。
	Code string
	// Name 是租户名。
	Name string
	// Status 是状态：StatusEnabled 或 StatusDisabled。
	Status int8
	// ExpiresAt 是到期时间，nil 表示不到期。
	ExpiresAt *time.Time
	// TimeZone 是这家租户的时区，是地区的名字，如 Asia/Shanghai。
	TimeZone string
	// CreatedAt 是创建时间，也就是注册时间。
	CreatedAt time.Time
	// UpdatedAt 是最后修改时间。
	UpdatedAt time.Time
}

// Usable 判断这家租户在 now 这个时刻能不能用：停用返回 ErrDisabled，到期返回 ErrExpired，能用返回 nil。
//
// 先看停用，再看到期：又停用又到期的，返回 ErrDisabled。状态只要不是启用就算停用。
// 到期时间不晚于 now 就算到期，正好等于 now 也算；没有到期时间的不会到期。
func (t *Tenant) Usable(now time.Time) error {
	if t.Status != StatusEnabled {
		return ErrDisabled
	}
	if t.ExpiresAt != nil && !t.ExpiresAt.After(now) {
		return ErrExpired
	}
	return nil
}

// NormalizeCode 把租户编号整理成库里存的样子：去掉首尾空白，转成大写。
// 存之前、查之前都要先用它：有的数据库比较字符串时分大小写。
func NormalizeCode(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// TenantRepo 是租户的存取接口（接口定义在使用方），data 包实现它。
type TenantRepo interface {
	// FindByCode 返回编号是 code 的租户，code 是 NormalizeCode 整理过的；没有时返回 ErrNotFound。
	FindByCode(ctx context.Context, code string) (*Tenant, error)
	// FindByID 返回租户 id，没有时返回 ErrNotFound。
	FindByID(ctx context.Context, id uint64) (*Tenant, error)
}

// TenantUsecase 是查租户的业务规则：按编号查、按 ID 查。别的模块通过 tenants.NewUsecase 拿到它。
//
// 它只管查，不判断租户能不能用：停用的、到期的租户照样返回，由调用方在合适的时候调 Tenant.Usable。
// 比如登录要先验密码，再说租户停没停用，所以不能在查的时候就拒绝。
type TenantUsecase struct {
	repo TenantRepo
}

// NewTenantUsecase 创建 TenantUsecase。
func NewTenantUsecase(repo TenantRepo) *TenantUsecase {
	return &TenantUsecase{repo: repo}
}

// GetTenant 返回租户 id，没有时返回 ErrNotFound。不判断租户能不能用。
func (uc *TenantUsecase) GetTenant(ctx context.Context, id uint64) (*Tenant, error) {
	return uc.repo.FindByID(ctx, id)
}

// GetTenantByCode 返回编号是 code 的租户，没有时返回 ErrNotFound。code 不分大小写，首尾可以有空白
// （先用 NormalizeCode 整理）。不判断租户能不能用。
func (uc *TenantUsecase) GetTenantByCode(ctx context.Context, code string) (*Tenant, error) {
	return uc.repo.FindByCode(ctx, NormalizeCode(code))
}
