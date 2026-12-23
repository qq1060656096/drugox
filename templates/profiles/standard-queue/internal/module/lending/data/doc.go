// Package data 是借阅的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（数据库），
// lending.go 的 lendingRepo 实现 biz.LendingRepo，读写表 readers、loans、lending_policies，
// 借出、还回一册用 book 模块的 stock 包，在同一个事务里完成。
//
// 仓储收发业务对象 biz.Reader、biz.Loan、biz.Policy；表的一行 readerRecord、loanRecord、policyRecord 只在本包里用，
// toBiz 只换形状，时间在这里填。读者的姓名由 biz 整理、校验好（见 biz.NewReader）。要对着库里的数据才能判断的规则
// （借阅上限、最后一册、应还时间、重复还书）在这里的事务里判断。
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
