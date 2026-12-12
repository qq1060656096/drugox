// Package data 是 article 模块的数据层：实现 biz.ArticleRepo，用 gorm 读写当前租户的库里的表 articles
// （表结构见项目 migrations/business 目录里模块是 article 的迁移），单篇文章读过之后缓存 cacheTTL，修改、删除之后删除缓存。
//
// 每次读写都通过 TenantDB.Use 在 ctx 里的租户的库上执行；缓存用按租户隔离的 bin，key 里自动带上租户 ID。
// 读写缓存放在 Use 的回调外面：回调期间占着一个数据库连接，不要在里面做慢操作。
//
// 表的一行和缓存里的 JSON 都用本包的 record 表示，不直接用 biz.Article：表结构、缓存格式和领域对象可以各自变化。
package data

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"

	"github.com/qq1060656096/drugox/profiles/saas/internal/module/article/biz"
)

const (
	// cacheTTL 是单篇文章在缓存里保留的时间。
	cacheTTL = 5 * time.Minute
	// findTimeout 是没命中缓存时查库的超时时间。mcache.Remember 合并并发调用时，
	// 传给查库函数的 ctx 不随请求取消，要自己设超时。
	findTimeout = 5 * time.Second
)

// record 是表 articles 的一行，也是单篇文章在缓存里的格式（JSON）。
type record struct {
	ID        uint64    `json:"id"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName 返回表名 articles，告诉 gorm 不要按结构体名推断。
func (record) TableName() string { return "articles" }

// toBiz 把 record 转成 biz.Article。两者字段相同，可以直接转换；
// 以后两边的字段不再一致时这里会编译失败，到时改成逐个字段赋值。
func (rec record) toBiz() biz.Article { return biz.Article(rec) }

// toRecord 把 biz.Article 转成 record，见 toBiz。
func toRecord(a biz.Article) record { return record(a) }

// TenantDB 在 ctx 里的租户的库上调用 fn，模块里是 tenantdb.New(a.DB)。ctx 里没有租户、租户没有租户库时
// 返回包装 tenantdb.ErrUnknownTenant 的错误。回调里只用 tx，不要把 tx 带出回调，不要在回调里再调用 Use。
type TenantDB interface {
	Use(ctx context.Context, fn func(tx *gorm.DB) error) error
}

// gormRepo 是 biz.ArticleRepo 的实现：在租户库上用 gorm 存取，加上单篇文章的读缓存。类型名不带模块名，module new 生成的名字才合乎 Go 的命名习惯。
type gormRepo struct {
	db    TenantDB
	cache mcache.Cache
}

// NewArticleRepo 返回在 db 的租户库上存取、用 c 缓存单篇文章的 biz.ArticleRepo。
// 模块里 db 是 tenantdb.New(a.DB)，c 是 a.Cache.MustBin("tenant")（scope: tenant，不同租户的缓存互不可见）。
func NewArticleRepo(db TenantDB, c mcache.Cache) biz.ArticleRepo {
	return &gormRepo{db: db, cache: c}
}

// List 按 ID 倒序（新的在前）返回第 page 页（从 1 开始）的 size 篇文章，以及文章总数，不走缓存。
func (r *gormRepo) List(ctx context.Context, page, size int) ([]biz.Article, int64, error) {
	var total int64
	var recs []record
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Model(&record{}).Count(&total).Error; err != nil {
			return fmt.Errorf("article: count: %w", err)
		}
		if err := tx.Order("id DESC").Offset((page - 1) * size).Limit(size).Find(&recs).Error; err != nil {
			return fmt.Errorf("article: list: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}
	items := make([]biz.Article, len(recs))
	for i, rec := range recs {
		items[i] = rec.toBiz()
	}
	return items, total, nil
}

// Get 返回 ID 为 id 的文章：先读缓存，没有再查库并缓存 cacheTTL；文章不存在时返回 biz.ErrNotFound，不缓存。
func (r *gormRepo) Get(ctx context.Context, id uint64) (biz.Article, error) {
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
		return biz.Article{}, err
	}
	return rec.toBiz(), nil
}

// Create 插入文章 a，填上 a.ID、a.CreatedAt、a.UpdatedAt。
func (r *gormRepo) Create(ctx context.Context, a *biz.Article) error {
	a.CreatedAt = now()
	a.UpdatedAt = a.CreatedAt // 时间不是零值时 gorm 不会再自动设置
	rec := toRecord(*a)
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(&rec).Error; err != nil {
			return fmt.Errorf("article: create: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	*a = rec.toBiz()
	return nil
}

// Update 按 a.ID 更新标题、正文和状态，并把修改时间设为当前时间；然后从库里读回整篇文章写进 a，删除缓存。
// 文章不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Update(ctx context.Context, a *biz.Article) error {
	var rec record
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		// 用 map 只更新这几列；map 里写了 updated_at，gorm 就不会再用它自己的当前时间覆盖
		err := tx.Model(&record{}).Where("id = ?", a.ID).Updates(map[string]any{
			"title":      a.Title,
			"body":       a.Body,
			"status":     a.Status,
			"updated_at": now(),
		}).Error
		if err != nil {
			return fmt.Errorf("article: update %d: %w", a.ID, err)
		}
		// 读回整行，补上 CreatedAt，也用它判断文章是否存在：
		// MySQL 默认只统计值真正变了的行，RowsAffected 为 0 不一定是不存在
		rec, err = find(tx, a.ID)
		return err
	})
	if err != nil {
		return err
	}
	*a = rec.toBiz()
	return r.forget(ctx, a.ID)
}

// Delete 删除 ID 为 id 的文章，然后删除缓存；文章不存在时返回 biz.ErrNotFound。
func (r *gormRepo) Delete(ctx context.Context, id uint64) error {
	err := r.db.Use(ctx, func(tx *gorm.DB) error {
		res := tx.Delete(&record{}, id)
		if res.Error != nil {
			return fmt.Errorf("article: delete %d: %w", id, res.Error)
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

// find 在 tx 上读 ID 为 id 的文章，不读缓存；不存在时返回 biz.ErrNotFound。
func find(tx *gorm.DB, id uint64) (record, error) {
	var rec record
	err := tx.First(&rec, id).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return record{}, biz.ErrNotFound
	}
	if err != nil {
		return record{}, fmt.Errorf("article: get %d: %w", id, err)
	}
	return rec, nil
}

// forget 删除文章 id 的缓存，修改、删除文章之后调用。
func (r *gormRepo) forget(ctx context.Context, id uint64) error {
	if err := r.cache.Delete(ctx, cacheKey(id)); err != nil {
		return fmt.Errorf("article: delete cache of %d: %w", id, err)
	}
	return nil
}

// cacheKey 返回文章 id 的缓存 key，cache 会自动加上 <prefix>:<bin>:t:<租户 ID>: 前缀。
func cacheKey(id uint64) string { return "article:" + strconv.FormatUint(id, 10) }

// now 返回截断到毫秒的当前时间，和表里 datetime(3) 的精度一致：
// 写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().Truncate(time.Millisecond) }
