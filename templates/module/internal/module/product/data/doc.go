//drugox:file crud

// Package data 是本模块的数据层（对应 Kratos 的 data）：data.go 里是本模块各个仓储共用的 Data（数据库和缓存），
// 其他文件各放一个仓储，实现 biz 里的存取接口，如 product.go 的 productRepo 实现 biz.ProductRepo。
//
// 表在应用的默认库里（config/config.yaml 的 database.default.default），缓存用 cache.bins.default。
// 每次读写从 Data 的 db.WithContext(ctx) 开始，带上调用方的 ctx：请求取消、超时时查询跟着停下。
// 几条语句要么都成功、要么都不做时放进一个事务：
//
//	err := r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
//		// 回调里只用 tx 读写；返回错误或 panic 时回滚，否则提交
//		return nil
//	})
//
// 读写缓存放在事务的回调外面：回调期间占着一个数据库连接，不要在里面做慢操作。
package data
