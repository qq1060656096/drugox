// Package data 是借阅的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（数据库），
// lending.go 的 lendingRepo 实现 biz.LendingRepo，读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成。
//
// 表在应用的默认库里（config/config.yaml 的 database.default.default），和 book 的表同一个库。
// 每次读写从 Data 的 db.WithContext(ctx) 开始，带上调用方的 ctx：请求取消、超时时查询跟着停下。
// 借书、还书各是一个事务：
//
//	err := r.data.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
//		// 回调里只用 tx 读写；返回错误或 panic 时回滚，否则提交
//		return nil
//	})
//
// 回调期间占着一个数据库连接，不要在里面做调用别的服务这样的慢操作。
package data
