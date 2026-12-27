package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/iscope"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/apps/biz"
)

// appRecord 是表 app 的一行。
type appRecord struct {
	ID         uint64 `gorm:"column:app_id;primaryKey"`
	Code       string `gorm:"column:app_code"`
	Name       string `gorm:"column:app_name"`
	Icon       string // Oracle 把空串存成 NULL，gorm 读成空串；Summary 也是
	Summary    string
	Detail     *string // 没写是 NULL
	Sort       int
	ChargeType int8
	Status     int8
	CreatedAt  time.Time
	UpdatedAt  time.Time
}

// TableName 返回表名 app。
func (appRecord) TableName() string { return "app" }

// toBiz 把 appRecord 转成 biz.App。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec appRecord) toBiz() *biz.App {
	a := &biz.App{
		ID: rec.ID, Code: rec.Code, Name: rec.Name, Icon: rec.Icon, Summary: rec.Summary, Sort: rec.Sort,
		ChargeType: rec.ChargeType, Status: rec.Status, CreatedAt: rec.CreatedAt.UTC(), UpdatedAt: rec.UpdatedAt.UTC(),
	}
	if rec.Detail != nil {
		a.Detail = *rec.Detail
	}
	return a
}

// toRecord 把 biz.App 转成 appRecord。
func toRecord(a *biz.App) appRecord {
	return appRecord{
		ID: a.ID, Code: a.Code, Name: a.Name, Icon: a.Icon, Summary: a.Summary, Detail: nullable(a.Detail), Sort: a.Sort,
		ChargeType: a.ChargeType, Status: a.Status, CreatedAt: a.CreatedAt, UpdatedAt: a.UpdatedAt,
	}
}

// nullable 把空串转成 nil，写进库里是 NULL。
func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// dependencyRecord 是表 app_dependency 的一行。
type dependencyRecord struct {
	AppID          uint64
	DependsOnAppID uint64
	CreatedAt      time.Time
}

// TableName 返回表名 app_dependency。
func (dependencyRecord) TableName() string { return "app_dependency" }

// appRepo 是 biz.AppRepo 的实现：读写表 app、app_dependency。
type appRepo struct{}

// NewAppRepo 返回在公共库上存取应用和依赖的 biz.AppRepo。
func NewAppRepo() biz.AppRepo { return &appRepo{} }

// Save 插入应用 a：先按编码查，有了返回 biz.ErrCodeTaken；插入失败时再查一次，
// 别人刚用了同一个编码（唯一索引冲突）也返回 biz.ErrCodeTaken。
func (r *appRepo) Save(ctx context.Context, a *biz.App) (*biz.App, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	rec := toRecord(a)
	if taken(db, rec.Code) {
		return nil, biz.ErrCodeTaken
	}
	if err := db.Create(&rec).Error; err != nil {
		if taken(db, rec.Code) {
			return nil, biz.ErrCodeTaken
		}
		return nil, fmt.Errorf("apps: create %q: %w", rec.Code, err)
	}
	return rec.toBiz(), nil
}

// taken 报告编码 code 有应用用了没有，查询失败时返回 false。
func taken(db *gorm.DB, code string) bool {
	var n int64
	return db.Model(&appRecord{}).Where("app_code = ?", code).Count(&n).Error == nil && n > 0
}

// Update 按 a.ID 改除编码和创建时间以外的列，读回整行返回。
func (r *appRepo) Update(ctx context.Context, a *biz.App) (*biz.App, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var rec appRecord
	// 用 map 写这几列，零值（如 sort 0、空简介）也会写进去
	err = db.Model(&appRecord{}).Where("app_id = ?", a.ID).Updates(map[string]any{
		"app_name": a.Name, "icon": a.Icon, "summary": a.Summary, "detail": nullable(a.Detail), "sort": a.Sort,
		"charge_type": a.ChargeType, "status": a.Status, "updated_at": a.UpdatedAt,
	}).Error
	if err != nil {
		return nil, fmt.Errorf("apps: update %q: %w", a.Code, err)
	}
	// 读回整行来判断应用在不在：MySQL 上值没变时改的行数是 0
	err = db.Where("app_id = ?", a.ID).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByCode 返回编码正好是 code 的应用，没有时返回 biz.ErrNotFound。
func (r *appRepo) FindByCode(ctx context.Context, code string) (*biz.App, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var rec appRecord
	err = db.Where("app_code = ?", code).Take(&rec).Error
	// 有的数据库比较字符串时不分大小写，读出来再原样比一次
	if errors.Is(err, gorm.ErrRecordNotFound) || err == nil && rec.Code != code {
		return nil, biz.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("apps: find %q: %w", code, err)
	}
	return rec.toBiz(), nil
}

// List 返回全部应用，按 sort 从小到大，一样时按 ID。
func (r *appRepo) List(ctx context.Context) ([]*biz.App, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var recs []appRecord
	err = db.Order("sort, app_id").Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("apps: list: %w", err)
	}
	apps := make([]*biz.App, len(recs))
	for i, rec := range recs {
		apps[i] = rec.toBiz()
	}
	return apps, nil
}

// Dependencies 返回全部依赖：应用 ID → 它直接依赖的应用 ID。
func (r *appRepo) Dependencies(ctx context.Context) (map[uint64][]uint64, error) {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return nil, err
	}
	var recs []dependencyRecord
	err = db.Order("app_id, depends_on_app_id").Find(&recs).Error
	if err != nil {
		return nil, fmt.Errorf("apps: list dependencies: %w", err)
	}
	deps := map[uint64][]uint64{}
	for _, rec := range recs {
		deps[rec.AppID] = append(deps[rec.AppID], rec.DependsOnAppID)
	}
	return deps, nil
}

// AddDependency 记下应用 appID 依赖应用 dependsOnID，记过了时什么都不做。
func (r *appRepo) AddDependency(ctx context.Context, appID, dependsOnID uint64, at time.Time) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	var n int64
	q := db.Model(&dependencyRecord{}).Where("app_id = ? AND depends_on_app_id = ?", appID, dependsOnID)
	if err := q.Count(&n).Error; err != nil {
		return fmt.Errorf("apps: check dependency %d -> %d: %w", appID, dependsOnID, err)
	}
	if n > 0 {
		return nil
	}
	err = db.Create(&dependencyRecord{AppID: appID, DependsOnAppID: dependsOnID, CreatedAt: at}).Error
	if err != nil {
		return fmt.Errorf("apps: add dependency %d -> %d: %w", appID, dependsOnID, err)
	}
	return nil
}

// RemoveDependency 删掉应用 appID 对应用 dependsOnID 的依赖，本来没有时什么都不做。
func (r *appRepo) RemoveDependency(ctx context.Context, appID, dependsOnID uint64) error {
	db, err := iscope.DB(ctx, iscope.Public)
	if err != nil {
		return err
	}
	err = db.Where("app_id = ? AND depends_on_app_id = ?", appID, dependsOnID).Delete(&dependencyRecord{}).Error
	if err != nil {
		return fmt.Errorf("apps: remove dependency %d -> %d: %w", appID, dependsOnID, err)
	}
	return nil
}
