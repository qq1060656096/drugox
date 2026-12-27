package data

import (
	"context"
	"fmt"
	"math/rand/v2"
	"slices"

	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/isequence"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// registerRepo 是 biz.RegisterRepo 的实现：往表 tenant 插一行，业务库从表 business_database 里挑。
type registerRepo struct {
	configured func() ([]string, error)
	pick       func(n int) int // 从 n 个里挑一个，返回下标，测试会换掉它
}

// NewRegisterRepo 返回在公共库上注册租户的 biz.RegisterRepo。
// configured 返回本进程的配置里有哪些业务库，模块里用 idb.Databases：只有这些库连得上，才能分给新租户。
func NewRegisterRepo(configured func() ([]string, error)) biz.RegisterRepo {
	return &registerRepo{configured: configured, pick: rand.IntN}
}

// Create 分配业务库并创建租户。先检查冲突再领号，减少持有号段锁的时间。
//
// 同时注册时，先查的那一步可能还看不到别人刚插的行，插入才撞上唯一键。这时整个事务回滚，再到事务外查一次是谁占的：
// PostgreSQL 上出过错的事务不能再用；各种数据库报唯一键冲突的错误也各不相同，所以不认错误，只看查到什么。
func (r *registerRepo) Create(ctx context.Context, reg *biz.Registration) (*biz.Tenant, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	names, err := r.configured()
	if err != nil {
		return nil, err
	}

	rec := record{
		Code:              reg.TenantCode,
		Name:              reg.TenantName,
		RegistrantContact: &reg.Mobile,
		Status:            biz.StatusEnabled,
		TimeZone:          reg.TimeZone,
		CreatedAt:         reg.Now,
		UpdatedAt:         reg.Now,
	}
	database, err := r.pickDatabase(db, names)
	if err != nil {
		return nil, err
	}
	rec.DBName = &database
	if err := taken(db, reg); err != nil {
		return nil, err
	}
	if rec.Code == "" {
		if rec.Code, err = isequence.Next(ctx, 0, isequence.TenantCode, reg.Now); err != nil {
			return nil, err
		}
	}
	// 这一条不写 SQL 日志：撞上唯一键不算故障，日志里的 SQL 和数据库报的错却都可能带着手机号。
	// 别的错误会返回，由调用方记
	if err := db.Session(&gorm.Session{Logger: logger.Discard}).Create(&rec).Error; err != nil {
		// 事务回滚后再查，查库失败时也不能把可能含手机号的插入错误带进日志。
		return nil, iscope.Recheck(ctx, fmt.Errorf("tenants: create tenant: %w", err), func(ctx context.Context) error {
			db, err := iscope.DB(ctx, iscope.Public)
			if err != nil {
				return err
			}
			return taken(db, reg)
		})
	}
	return rec.toBiz(), nil
}

// pickDatabase 从收新租户、而且在 names（本进程配置里的业务库）里的业务库中随机挑一个，返回库名；
// 一个都没有时返回 biz.ErrNoDatabase。
func (r *registerRepo) pickDatabase(db *gorm.DB, names []string) (string, error) {
	var open []string
	err := db.Model(&databaseRecord{}).Where("accept_new_tenant = ?", flag(true)).Order("name").Pluck("name", &open).Error
	if err != nil {
		return "", fmt.Errorf("tenants: find databases that accept new tenants: %w", err)
	}
	open = slices.DeleteFunc(open, func(name string) bool { return !slices.Contains(names, name) })
	if len(open) == 0 {
		return "", biz.ErrNoDatabase
	}
	return open[r.pick(len(open))], nil
}

// taken 查注册人的号、自己填的编号有没有被占：号注册过返回 biz.ErrContactRegistered，编号被占返回 biz.ErrCodeTaken，
// 都没有返回 nil。db 是带着 ctx 的库，或者注册的事务。
func taken(db *gorm.DB, reg *biz.Registration) error {
	var n int64
	if err := db.Model(&record{}).Where("registrant_contact = ?", reg.Mobile).Count(&n).Error; err != nil {
		return fmt.Errorf("tenants: find by registrant contact: %w", err)
	}
	if n > 0 {
		return biz.ErrContactRegistered
	}
	if reg.TenantCode == "" {
		return nil
	}
	if err := db.Model(&record{}).Where("tenant_code = ?", reg.TenantCode).Count(&n).Error; err != nil {
		return fmt.Errorf("tenants: find by code %q: %w", reg.TenantCode, err)
	}
	if n > 0 {
		return biz.ErrCodeTaken
	}
	return nil
}
