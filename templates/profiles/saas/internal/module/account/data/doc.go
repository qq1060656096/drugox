// Package data 是账号模块的数据层。仓储用 iscope.DB 从 ctx 取公共库。account.go 的 accountRepo
// 实现 biz.AccountRepo，读表 tenant_account。
//
// 各个租户的账号在同一张表里，idb 不会替查询加 tenant_id 的条件，所以本包的读写都从 rows 开始，
// 它按 ctx 里的租户过滤；认不出租户时返回包着 idb.ErrUnknownTenant 的错误。
//
// 建账号、停用和删除账号不在本包：别的模块在自己的事务里做，见 txn 包。
package data
