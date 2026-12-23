//drugox:file crud

package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/module/internal/module/product/biz"
)

const (
	// cacheTTL 是一条记录在缓存里保留的时间。
	cacheTTL = 5 * time.Minute
	// findTimeout 是没命中缓存时查库的超时时间。mcache.Remember 合并并发调用时，
	// 传给查库函数的 ctx 不随请求取消，要自己设超时。
	findTimeout = 5 * time.Second
)

// record 是表 products 的一行，也是一条记录在缓存里的格式（JSON）。不直接用 biz.Product：
// 表结构、缓存格式和领域对象可以各自变化。
type record struct {
	ID          uint64    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// TableName 返回表名 products，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "products" }

// toBiz 把 record 转成 biz.Product。
func (rec record) toBiz() *biz.Product {
	return &biz.Product{
		ID:          rec.ID,
		Name:        rec.Name,
		Description: rec.Description,
		Status:      rec.Status,
		CreatedAt:   rec.CreatedAt,
		UpdatedAt:   rec.UpdatedAt,
	}
}

// toRecord 把 biz.Product 转成 record。
func toRecord(p *biz.Product) record {
	return record{
		ID:          p.ID,
		Name:        p.Name,
		Description: p.Description,
		Status:      p.Status,
		CreatedAt:   p.CreatedAt,
		UpdatedAt:   p.UpdatedAt,
	}
}

// productRepo 是 biz.ProductRepo 的实现：用 gorm 读写表 products（表结构见项目迁移目录里模块是 product 的迁移），
// 详情读过之后缓存 cacheTTL，修改、删除之后删除缓存。
type productRepo struct {
	data *Data
}

// NewProductRepo 返回在 data 的数据库上存取、用 data 的缓存缓存详情的 biz.ProductRepo。
func NewProductRepo(data *Data) biz.ProductRepo {
	return &productRepo{data: data}
}

// Save 插入记录 p，返回保存后的整条记录（填上 ID、CreatedAt、UpdatedAt）。
func (r *productRepo) Save(ctx context.Context, p *biz.Product) (*biz.Product, error) {
	rec := toRecord(p)
	rec.CreatedAt = now()
	rec.UpdatedAt = rec.CreatedAt // 时间不是零值时 gorm 不会再自动设置
	if err := r.data.db.WithContext(ctx).Create(&rec).Error; err != nil {
		return nil, fmt.Errorf("product: create: %w", err)
	}
	return rec.toBiz(), nil
}

// Update 按 p.ID 更新名称、描述和状态，并把修改时间设为当前时间；然后从库里读回整条记录返回，删除缓存。
// 记录不存在时返回 biz.ErrNotFound。
func (r *productRepo) Update(ctx context.Context, p *biz.Product) (*biz.Product, error) {
	db := r.data.db.WithContext(ctx)
	// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
	err := db.Model(&record{}).Where("id = ?", p.ID).Updates(map[string]any{
		"name":        p.Name,
		"description": p.Description,
		"status":      p.Status,
		"updated_at":  now(),
	}).Error
	if err != nil {
		return nil, fmt.Errorf("product: update %d: %w", p.ID, err)
	}
	// 读回整行，补上 CreatedAt，也用它判断记录是否存在：
	// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
	rec, err := find(db, p.ID)
	if err != nil {
		return nil, err
	}
	if err := r.forget(ctx, p.ID); err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 返回 ID 为 id 的记录：先读缓存，没有再查库并缓存 cacheTTL；不存在时返回 biz.ErrNotFound，不缓存。
func (r *productRepo) FindByID(ctx context.Context, id uint64) (*biz.Product, error) {
	rec, err := mcache.Remember(ctx, r.data.cache, cacheKey(id), cacheTTL, func(ctx context.Context) (record, error) {
		// 合并并发调用时这里的 ctx 不随请求取消，见 findTimeout
		ctx, cancel := context.WithTimeout(ctx, findTimeout)
		defer cancel()
		return find(r.data.db.WithContext(ctx), id)
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 条记录，以及记录总数，不走缓存。
func (r *productRepo) List(ctx context.Context, page, size int) ([]*biz.Product, int64, error) {
	db := r.data.db.WithContext(ctx)
	var total int64
	if err := db.Model(&record{}).Count(&total).Error; err != nil {
		return nil, 0, fmt.Errorf("product: count: %w", err)
	}
	var recs []record
	if err := db.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
		return nil, 0, fmt.Errorf("product: list: %w", err)
	}
	items := make([]*biz.Product, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 删除 ID 为 id 的记录，然后删除缓存；不存在时返回 biz.ErrNotFound。
func (r *productRepo) Delete(ctx context.Context, id uint64) error {
	res := r.data.db.WithContext(ctx).Delete(&record{}, id)
	if res.Error != nil {
		return fmt.Errorf("product: delete %d: %w", id, res.Error)
	}
	if res.RowsAffected == 0 {
		return biz.ErrNotFound
	}
	return r.forget(ctx, id)
}

//drugox:if job

// PurgeInactive 删除状态是停用、最后修改时间早于 before 的记录，每批最多 batch 条：查出一批 ID，删掉，
// 再删掉它们的缓存，直到不满一批为止；返回删除的条数。
func (r *productRepo) PurgeInactive(ctx context.Context, before time.Time, batch int) (int64, error) {
	// 表里的时间是 UTC（见 now），比较前把 before 也换成 UTC：SQLite 把时间按原时区存成文本、按文本比较，
	// 不换的话东八区的 before 会比同一时刻的 UTC 时间大，没到期的记录也会被删
	before = before.UTC()
	db := r.data.db.WithContext(ctx)
	inactive := func() *gorm.DB {
		return db.Model(&record{}).Where("status = ? AND updated_at < ?", biz.StatusInactive, before)
	}
	var total int64
	for {
		var recs []record
		if err := inactive().Order("id").Limit(batch).Find(&recs).Error; err != nil {
			return total, fmt.Errorf("product: purge inactive: %w", err)
		}
		if len(recs) == 0 {
			return total, nil
		}
		ids := make([]uint64, len(recs))
		for i, rec := range recs {
			ids[i] = rec.ID
		}
		// 带上条件再删：查出来之后又被重新启用的记录不删
		res := inactive().Delete(&record{}, ids)
		if res.Error != nil {
			return total, fmt.Errorf("product: purge inactive: %w", res.Error)
		}
		total += res.RowsAffected
		for _, rec := range recs {
			if err := r.forget(ctx, rec.ID); err != nil {
				return total, err
			}
		}
		if len(recs) < batch {
			return total, nil
		}
	}
}

//drugox:end

// find 在 db 上读 ID 为 id 的记录，不读缓存；不存在时返回 biz.ErrNotFound。db 是带着 ctx 的库或事务。
func find(db *gorm.DB, id uint64) (record, error) {
	var rec record
	err := db.First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("product: get %d: %w", id, err)
	}
	return rec, nil
}

// forget 删除记录 id 的缓存，修改、删除之后调用：之后的读取不会再拿到旧值。
func (r *productRepo) forget(ctx context.Context, id uint64) error {
	if err := r.data.cache.Delete(ctx, cacheKey(id)); err != nil {
		return fmt.Errorf("product: delete cache of %d: %w", id, err)
	}
	return nil
}

// cacheKey 返回记录 id 的缓存 key，cache 会自动加上 <prefix>:<bin>: 前缀。
func cacheKey(id uint64) string { return "product:" + strconv.FormatUint(id, 10) }
