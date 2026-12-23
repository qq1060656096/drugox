//drugox:file crud

package data

import (
	"time"

	"gorm.io/gorm"

	"github.com/qq1060656096/drugox/mcache"
)

// Data 是本模块各个仓储共用的数据源：数据库和缓存。模块的 Boot 里用 NewData 创建一个，交给各个 NewXxxRepo。
type Data struct {
	db    *gorm.DB
	cache mcache.Cache
}

// NewData 返回在 db 上读写、用 cache 缓存的 Data。模块里 db 是应用的默认库 a.DB.MustDefault()，
// cache 是 a.Cache.Bin("default")。db 没有绑定 ctx，仓储每次读写用 db.WithContext(ctx)。
func NewData(db *gorm.DB, cache mcache.Cache) *Data {
	return &Data{db: db, cache: cache}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致：写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
