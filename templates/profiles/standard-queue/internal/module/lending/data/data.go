package data

import (
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
)

// Data 是本模块仓储共用的数据源：数据库和图书详情所在的缓存。模块里用 NewData 创建，交给 NewLendingRepo。
type Data struct {
	db    *gorm.DB
	cache mcache.Cache
}

// NewData 返回在 db 上读写、删除缓存 cache 里图书详情的 Data。模块里 db 是应用的默认库 a.DB.MustDefault()，
// cache 是 a.Cache.Bin("default")，和 book 模块用的是同一个库、同一个 bin。db 没有绑定 ctx，仓储每次读写用 db.WithContext(ctx)。
func NewData(db *gorm.DB, cache mcache.Cache) *Data {
	return &Data{db: db, cache: cache}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
