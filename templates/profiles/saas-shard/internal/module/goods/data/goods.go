package data

import (
	"context"
	"errors"
	"fmt"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/infra/idb"
	"github.com/qq1060656096/drugox/templates/profiles/saas-shard/internal/module/goods/biz"
)

// record 是表 goods 的一行。TenantID 只在本包里用，不交给上层。
type record struct {
	ID        uint64 `gorm:"column:goods_id;primaryKey"`
	TenantID  uint64
	Name      string
	Price     int64
	Status    int
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName 返回表名 goods。
func (record) TableName() string { return "goods" }

// toBiz 把 record 转成 biz.Goods。有的驱动按本地时区返回时间，这里都换成 UTC。
func (rec record) toBiz() *biz.Goods {
	return &biz.Goods{
		ID:        rec.ID,
		Name:      rec.Name,
		Price:     rec.Price,
		Status:    rec.Status,
		CreatedAt: rec.CreatedAt.UTC(),
		UpdatedAt: rec.UpdatedAt.UTC(),
	}
}

// toRecord 把 biz.Goods 转成租户 tenantID 的 record。
func toRecord(tenantID uint64, g *biz.Goods) record {
	return record{
		ID:        g.ID,
		TenantID:  tenantID,
		Name:      g.Name,
		Price:     g.Price,
		Status:    g.Status,
		CreatedAt: g.CreatedAt,
		UpdatedAt: g.UpdatedAt,
	}
}

// rows 返回在 tx 上读写表 goods 里 ctx 的租户的行的查询，除了新建，本模块的读写都从它开始。
// 取不到租户时查询带着错误，不会执行。
func rows(tx *gorm.DB) *gorm.DB {
	q := tx.Model(&record{})
	id, err := idb.TenantID(tx.Statement.Context)
	if err != nil {
		_ = q.AddError(err)
		return q
	}
	return q.Where("tenant_id = ?", id)
}

// goodsRepo 是 biz.GoodsRepo 的实现：读写当前租户所在的业务库的表 goods。
type goodsRepo struct {
	data *Data
}

// NewGoodsRepo 返回在 data 的业务库上存取的 biz.GoodsRepo。
func NewGoodsRepo(data *Data) biz.GoodsRepo { return &goodsRepo{data: data} }

// Save 给当前租户插入商品 g，返回保存后的整个商品（填上 ID）。
func (r *goodsRepo) Save(ctx context.Context, g *biz.Goods) (*biz.Goods, error) {
	var rec record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		tenantID, err := idb.TenantID(tx.Statement.Context)
		if err != nil {
			return err
		}
		rec = toRecord(tenantID, g)
		return tx.Create(&rec).Error // 时间不是零值，gorm 不会再自动设置
	})
	if err != nil {
		return nil, fmt.Errorf("goods: create: %w", err)
	}
	return rec.toBiz(), nil
}

// Update 按 g.ID 更新名字、单价、状态和修改时间，再在同一个事务里读回整行返回。
// 当前租户没有这个商品时返回 biz.ErrNotFound。
func (r *goodsRepo) Update(ctx context.Context, g *biz.Goods) (*biz.Goods, error) {
	var rec record
	err := r.data.db.Transaction(ctx, func(tx *gorm.DB) error {
		// 用 map 只更新这几列，零值（如单价 0）也会写进去；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
		err := rows(tx).Where("goods_id = ?", g.ID).Updates(map[string]any{
			"name":       g.Name,
			"price":      g.Price,
			"status":     g.Status,
			"updated_at": g.UpdatedAt,
		}).Error
		if err != nil {
			return fmt.Errorf("goods: update %d: %w", g.ID, err)
		}
		// 读回整行，补上 CreatedAt，也用它判断商品是否存在：
		// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
		rec, err = find(tx, g.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// FindByID 返回当前租户的商品 id，没有时返回 biz.ErrNotFound。
func (r *goodsRepo) FindByID(ctx context.Context, id uint64) (*biz.Goods, error) {
	var rec record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		var err error
		rec, err = find(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return rec.toBiz(), nil
}

// List 按 ID 倒序返回当前租户第 page 页的 size 个商品，以及这家租户的商品总数。
func (r *goodsRepo) List(ctx context.Context, page, size int) ([]*biz.Goods, int64, error) {
	var total int64
	var recs []record
	err := r.data.db.Use(ctx, func(tx *gorm.DB) error {
		if err := rows(tx).Count(&total).Error; err != nil {
			return err
		}
		return rows(tx).Order("goods_id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error
	})
	if err != nil {
		return nil, 0, fmt.Errorf("goods: list: %w", err)
	}
	items := make([]*biz.Goods, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Delete 删除当前租户的商品 id，没有时返回 biz.ErrNotFound。
func (r *goodsRepo) Delete(ctx context.Context, id uint64) error {
	return r.data.db.Use(ctx, func(tx *gorm.DB) error {
		res := rows(tx).Where("goods_id = ?", id).Delete(&record{})
		if res.Error != nil {
			return fmt.Errorf("goods: delete %d: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrNotFound
		}
		return nil
	})
}

// find 在 tx 上读当前租户的商品 id，没有时返回 biz.ErrNotFound。
func find(tx *gorm.DB, id uint64) (record, error) {
	var rec record
	err := rows(tx).Where("goods_id = ?", id).First(&rec).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("goods: get %d: %w", id, err)
	}
	return rec, nil
}
