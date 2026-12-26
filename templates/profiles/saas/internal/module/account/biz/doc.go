// Package biz 是账号模块的业务层：业务对象 Account，存取接口 AccountRepo，按登录名、按 id、按一批 id 找账号的规则
// AccountUsecase，以及登录名怎么整理（NormalizeLoginName）。不依赖 HTTP 和数据库，AccountRepo 由 data 包实现。
//
// 建账号、停用和删除账号不在 AccountUsecase 里：它们要和别的模块的记录在同一个事务里做，见 txn 包。
package biz
