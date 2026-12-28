package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
)

// subscriptionRecord 是表 tenant_app 的一行。TenantID 只在本包里用，不交给上层。
type subscriptionRecord struct {
	ID        uint64 `gorm:"column:subscription_id;primaryKey"`
	TenantID  uint64
	AppID     uint64
	Status    int8
	ExpiresAt *time.Time // 不到期是 NULL
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回表名 tenant_app。
func (subscriptionRecord) TableName() string { return "tenant_app" }

// toBiz 把 subscriptionRecord 转成 biz.Subscription，时间都换成 UTC。
func (rec subscriptionRecord) toBiz() *biz.Subscription {
	s := &biz.Subscription{
		ID: rec.ID, AppID: rec.AppID, Status: rec.Status, CreatedAt: rec.CreatedAt.UTC(), UpdatedAt: rec.UpdatedAt.UTC(),
	}
	if rec.ExpiresAt != nil {
		at := rec.ExpiresAt.UTC()
		s.ExpiresAt = &at
	}
	return s
}

// subscriptionRepo 是 biz.SubscriptionRepo 的实现：读写当前租户在表 tenant_app 里的行。
type subscriptionRepo struct{}

// NewSubscriptionRepo 返回在公共库上存取开通记录的 biz.SubscriptionRepo。
func NewSubscriptionRepo() biz.SubscriptionRepo { return &subscriptionRepo{} }

// List 按开通的先后返回当前租户的全部开通记录。
func (r *subscriptionRepo) List(ctx context.Context) ([]*biz.Subscription, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var recs []subscriptionRecord
	err = rows(db).Order("subscription_id").Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("apps: list subscriptions: %w", err)
	}
	items := make([]*biz.Subscription, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, nil
}

// Save 由租户和应用的联合唯一索引防止重复开通。
func (r *subscriptionRepo) Save(ctx context.Context, s *biz.Subscription) (*biz.Subscription, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	tenantID, err := idb.TenantID(ctx)
	if err != nil {
		return nil, err
	}
	rec := subscriptionRecord{
		TenantID: tenantID, AppID: s.AppID, Status: s.Status, ExpiresAt: s.ExpiresAt,
		CreatedAt: s.CreatedAt, UpdatedAt: s.UpdatedAt,
	}
	// 冲突时跳过插入，避免在写入失败的事务里继续查重。
	res := db.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "tenant_id"}, {Name: "app_id"}}, DoNothing: true}).Create(&rec)
	if res.Error != nil {
		return nil, fmt.Errorf("apps: create subscription: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return nil, biz.ErrInstalled
	}
	return rec.toBiz(), nil
}

// Update 按 s.ID 改状态、到期时间和修改时间，读回整行返回；当前租户没有这条记录时返回 biz.ErrNotInstalled。
func (r *subscriptionRepo) Update(ctx context.Context, s *biz.Subscription) (*biz.Subscription, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var rec subscriptionRecord
	// 用 map 写这几列：到期时间是 nil 时也要写成 NULL
	err = rows(db).Where("subscription_id = ?", s.ID).Updates(map[string]any{
		"status": s.Status, "expires_at": s.ExpiresAt, "updated_at": s.UpdatedAt,
	}).Error
	if err != nil {
		return nil, fmt.Errorf("apps: update subscription %d: %w", s.ID, err)
	}
	// 读回整行来判断记录在不在：MySQL 上值没变时改的行数是 0
	err = rows(db).Where("subscription_id = ?", s.ID).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotInstalled
	}
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}
