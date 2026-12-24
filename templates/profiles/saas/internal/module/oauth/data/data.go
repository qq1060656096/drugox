package data

import "gorm.io/gorm"

// Data 是本模块仓储共用的数据源：公共库。模块的 Boot 里用 NewData 创建，交给 NewRefreshTokenRepo。
type Data struct {
	db *gorm.DB
}

// NewData 返回在 db 上读写的 Data。模块里 db 是应用的默认库 a.DB.MustDefault()，也就是公共库。
// db 没有绑定 ctx，仓储每次读写用 db.WithContext(ctx)。
func NewData(db *gorm.DB) *Data {
	return &Data{db: db}
}
