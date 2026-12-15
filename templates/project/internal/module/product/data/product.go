// Package data 是本模块的数据层：实现 biz.ProductRepo，用 gorm 读写表 products
// （表结构见项目 migrations/business/ 里模块是 product 的迁移），详情读过之后缓存 cacheTTL，修改、删除之后删除缓存。
//
// 每次读写都通过 DB.Use 在业务库上执行：单库项目是 business 分组的库，多租户项目是 ctx 里的租户的库。
// 缓存用配置里的 bin default：多租户项目里它按租户隔离，key 里自动带上租户 ID。
// 读写缓存放在 Use 的回调外面：回调期间占着一个数据库连接，不要在里面做慢操作。
//
// 表的一行和缓存里的 JSON 都用本包的 record 表示，不直接用 biz.Product：表结构、缓存格式和领域对象可以各自变化。
package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/templates/project/internal/module/product/biz"
)

const (
	// cacheTTL 是一条记录在缓存里保留的时间。
	cacheTTL = 5 * time.Minute
	// findTimeout 是没命中缓存时查库的超时时间。mcache.Remember 合并并发调用时，
	// 传给查库函数的 ctx 不随请求取消，要自己设超时。
	findTimeout = 5 * time.Second
)

// record 是表 products 的一行，也是一条记录在缓存里的格式（JSON）。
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

// toBiz 把 record 转成 biz.Product。两者字段相同，可以直接转换；
// 以后两边的字段不再一致时这里会编译失败，到时改成逐个字段赋值。
func (rec record) toBiz() biz.Product { return biz.Product(rec) }

// toRecord 把 biz.Product 转成 record，见 toBiz。
func toRecord(p biz.Product) record { return record(p) }

// DB 是业务库，模块里是 bizdb.New(a.DB)：在 ctx 对应的业务库上调用 fn。
// 多租户项目里 ctx 没有租户、租户没有库时返回包装 bizdb.ErrUnknownTenant 的错误。
type DB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// gormRepo 是 biz.ProductRepo 的实现。类型名不带模块名，module new 生成的名字才合乎 Go 的命名习惯。
type gormRepo struct {
	db    DB
	cache mcache.Cache
}

// NewProductRepo 返回在业务库 db 上存取、用 c 缓存详情的 biz.ProductRepo。
func NewProductRepo(db DB, c mcache.Cache) biz.ProductRepo {
	return &gormRepo{db: db, cache: c}
}

// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 条记录，以及记录总数，不走缓存。
func (r *gormRepo) List(ctx context.Context, page, size int) ([]biz.Product, int64, error) {
	var total int64
	var recs []record
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
			return fmt.Errorf("product: count: %w", err)
		}
		if err := tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
			return fmt.Errorf("product: list: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	items := make([]biz.Product, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Get 返回 ID 为 id 的记录：先读缓存，没有再查库并缓存 cacheTTL；不存在时返回 biz.ErrNotFound，不缓存。
func (r *gormRepo) Get(ctx context.Context, id uint64) (biz.Product, error) {
	// 合并并发调用时 fn 收到的 ctx 不随请求取消，但还带着租户 ID
	rec, err := mcache.Remember(ctx, r.cache, cacheKey(id), cacheTTL, func(ctx context.Context) (record, error) {
		ctx, cancel := context.WithTimeout(ctx, findTimeout)
		defer cancel()
		var rec record
		err := r.db.Use(ctx, func(tx *gorm.DB) error {
			var err error
			rec, err = find(tx, id)
			return err
		})
		return rec, err
	})
	if err != nil {
		return biz.Product{}, err
	}
	return rec.toBiz(), nil
}

// Create 插入记录 p，填上 p.ID、p.CreatedAt、p.UpdatedAt。
func (r *gormRepo) Create(ctx context.Context, p *biz.Product) error {
	p.CreatedAt = now()
	p.UpdatedAt = p.CreatedAt // 时间不是零值时 gorm 不会再自动设置
	rec := toRecord(*p)
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(&rec).Error; err != nil {
			return fmt.Errorf("product: create: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	*p = rec.toBiz()
	return nil
}

// Update 按 p.ID 更新名称、描述和状态，并把修改时间设为当前时间；然后从库里读回整条记录写进 p，删除缓存。
// 记录不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Update(ctx context.Context, p *biz.Product) error {
	var rec record
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
		err := tx.Model(&record{}).Where("id = ?", p.ID).Updates(map[string]any{
			"name":        p.Name,
			"description": p.Description,
			"status":      p.Status,
			"updated_at":  now(),
		}).Error
		if err != nil {
			return fmt.Errorf("product: update %d: %w", p.ID, err)
		}
		// 读回整行，补上 CreatedAt，也用它判断记录是否存在：
		// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
		rec, err = find(tx, p.ID)
		return err
	})
	if err != nil {
		return err
	}
	*p = rec.toBiz()
	return r.forget(ctx, p.ID)
}

// Delete 删除 ID 为 id 的记录，然后删除缓存；不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Delete(ctx context.Context, id uint64) error {
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		res := tx.Delete(&record{}, id)
		if res.Error != nil {
			return fmt.Errorf("product: delete %d: %w", id, res.Error)
		}
		if res.RowsAffected == 0 {
			return biz.ErrNotFound
		}
		return nil
	})
	if err != nil {
		return err
	}
	return r.forget(ctx, id)
}

// find 在 tx 上读 ID 为 id 的记录，不读缓存；不存在时返回 biz.ErrNotFound。
func find(tx *gorm.DB, id uint64) (record, error) {
	var rec record
	err := tx.First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("product: get %d: %w", id, err)
	}
	return rec, nil
}

// forget 删除记录 id 的缓存，修改、删除之后调用：之后的读取不会再拿到旧值。
func (r *gormRepo) forget(ctx context.Context, id uint64) error {
	if err := r.cache.Delete(ctx, cacheKey(id)); err != nil {
		return fmt.Errorf("product: delete cache of %d: %w", id, err)
	}
	return nil
}

// cacheKey 返回记录 id 的缓存 key，cache 会自动加上 <prefix>:<bin>: 前缀（按租户隔离时还有 t:<租户 ID>:）。
func cacheKey(id uint64) string { return "product:" + strconv.FormatUint(id, 10) }

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致：写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
