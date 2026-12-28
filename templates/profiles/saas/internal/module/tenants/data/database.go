package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mdb"

	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas/internal/module/tenants/biz"
)

// Configured 检查直连或来源连接是否存在，列出登记信息时不会创建新池。
func Configured(dbs *mdb.Manager) func(name, source string) bool {
	return func(name, source string) bool {
		if source == "" {
			_, err := dbs.Conn(idb.BusinessGroup, name)
			return err == nil
		}
		base, err := dbs.Conn("cluster", source)
		if err != nil {
			return false
		}
		_, err = base.WithDatabase(name)
		return err == nil
	}
}

// databaseRecord 是表 business_database 的一行。
type databaseRecord struct {
	ID              uint64    `gorm:"column:business_database_id;primaryKey"`
	Name            string    `gorm:"column:name"`
	ConnectionName  string    `gorm:"column:connection_name"`
	AcceptNewTenant int8      `gorm:"column:accept_new_tenant"` // 1 收，0 不收；列是整数，PostgreSQL 不能直接存布尔值
	CreatedAt       time.Time `gorm:"column:created_at"`
	UpdatedAt       time.Time `gorm:"column:updated_at"`
}

// TableName 返回表名 business_database。
func (databaseRecord) TableName() string { return "business_database" }

// toBiz 把 databaseRecord 转成 biz.Database，tenants 是分到这个库的租户有几家。
func (rec databaseRecord) toBiz(tenants int64) *biz.Database {
	return &biz.Database{
		Name:            rec.Name,
		ConnectionName:  rec.ConnectionName,
		AcceptNewTenant: rec.AcceptNewTenant == 1,
		TenantCount:     tenants,
		CreatedAt:       rec.CreatedAt.UTC(),
		UpdatedAt:       rec.UpdatedAt.UTC(),
	}
}

// flag 把布尔值转成列里存的 1、0。
func flag(b bool) int8 {
	if b {
		return 1
	}
	return 0
}

// databaseRepo 是 biz.DatabaseRepo 的实现：读写表 business_database，租户有几家从表 tenant 数。
type databaseRepo struct{}

// NewDatabaseRepo 返回在公共库上存取业务库登记的 biz.DatabaseRepo。
func NewDatabaseRepo() biz.DatabaseRepo { return &databaseRepo{} }

// Save 登记业务库 d：先按名字查，登记过时返回 biz.ErrDatabaseExists；插入失败时再查一次，
// 别人刚登记了同一个库（唯一索引冲突）也返回 biz.ErrDatabaseExists。
func (r *databaseRepo) Save(ctx context.Context, d *biz.Database) (*biz.Database, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	if registered(db, d.Name) {
		return nil, biz.ErrDatabaseExists
	}
	rec := databaseRecord{Name: d.Name, ConnectionName: d.ConnectionName, AcceptNewTenant: flag(d.AcceptNewTenant), CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt}
	if err := db.Create(&rec).Error; err != nil {
		if registered(db, d.Name) {
			return nil, biz.ErrDatabaseExists
		}
		return nil, fmt.Errorf("tenants: add database %q: %w", d.Name, err)
	}
	return findDatabase(db, d.Name)
}

// registered 报告业务库 name 登记过没有，查询失败时返回 false。db 是带着 ctx 的库。
func registered(db *gorm.DB, name string) bool {
	var n int64
	return db.Model(&databaseRecord{}).Where("name = ?", name).Count(&n).Error == nil && n > 0
}

// Update 改业务库 d.Name 收不收新租户和修改时间，读回来返回；没登记过时返回 biz.ErrDatabaseNotFound。
func (r *databaseRepo) Update(ctx context.Context, d *biz.Database) (*biz.Database, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	err = db.Exec("UPDATE business_database SET accept_new_tenant = ?, updated_at = ? WHERE name = ?",
		flag(d.AcceptNewTenant), d.UpdatedAt, d.Name).Error
	if err != nil {
		return nil, fmt.Errorf("tenants: update database %q: %w", d.Name, err)
	}
	// 登没登记过看读不读得到，不看改了几行：MySQL 上值没变时改的行数也是 0
	return findDatabase(db, d.Name)
}

// findDatabase 返回登记过的业务库 name，没登记过时返回 biz.ErrDatabaseNotFound。db 是带着 ctx 的库。
func findDatabase(db *gorm.DB, name string) (*biz.Database, error) {
	var rec databaseRecord
	err := db.Where("name = ?", name).Take(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, biz.ErrDatabaseNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("tenants: find database %q: %w", name, err)
	}
	var tenants int64
	if err := db.Model(&record{}).Where("db_name = ?", rec.Name).Count(&tenants).Error; err != nil {
		return nil, fmt.Errorf("tenants: count tenants in database %q: %w", name, err)
	}
	return rec.toBiz(tenants), nil
}

// List 按名字的顺序返回登记过的全部业务库。
func (r *databaseRepo) List(ctx context.Context) ([]*biz.Database, error) {
	db, err := idb.Public.DB(ctx)
	if err != nil {
		return nil, err
	}
	var recs []databaseRecord
	if err := db.Order("name").Find(&recs).Error; err != nil {
		return nil, fmt.Errorf("tenants: list databases: %w", err)
	}
	var counts []struct {
		DBName  string `gorm:"column:db_name"`
		Tenants int64  `gorm:"column:tenants"`
	}
	err = db.Raw("SELECT db_name, COUNT(*) AS tenants FROM tenant WHERE db_name IS NOT NULL GROUP BY db_name").Scan(&counts).Error
	if err != nil {
		return nil, fmt.Errorf("tenants: count tenants by database: %w", err)
	}
	tenants := make(map[string]int64, len(counts))
	for _, c := range counts {
		tenants[c.DBName] = c.Tenants
	}
	items := make([]*biz.Database, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz(tenants[rec.Name])
	}
	return items, nil
}
