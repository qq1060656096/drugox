//drugox:file crud

package data

import (
	"time"

	"gorm.io/gorm"
)

// Data 是本模块各个仓储共用的数据源：数据库。模块的 Boot 里用 NewData 创建一个，交给各个 NewXxxRepo。
// 模块要用缓存、别的存储时，把它们也放在这里。
type Data struct {
	db *gorm.DB
}

// NewData 返回在 db 上读写的 Data。模块里 db 是应用的默认库 a.DB.MustDefault()。
// db 没有绑定 ctx，仓储每次读写用 db.WithContext(ctx)。
func NewData(db *gorm.DB) *Data {
	return &Data{db: db}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致：写入后留在结构体里的时间和之后从库里读出来的相同。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
