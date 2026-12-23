package data

import (
	"time"

	"gorm.io/gorm"
)

// Data 是本模块仓储共用的数据源：数据库（本模块不用缓存）。模块里用 NewData 创建，交给 NewNoticeRepo。
type Data struct {
	db *gorm.DB
}

// NewData 返回在 db 上读写的 Data。模块里 db 是应用的默认库 a.DB.MustDefault()，和 book、lending 模块用的是同一个库。
// db 没有绑定 ctx，仓储每次读写用 db.WithContext(ctx)。
func NewData(db *gorm.DB) *Data {
	return &Data{db: db}
}

// now 返回截断到毫秒的当前时间（UTC），和表里时间列的精度一致。
func now() time.Time { return time.Now().UTC().Truncate(time.Millisecond) }
