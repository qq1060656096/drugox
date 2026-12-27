// Package txn 是登录模块给别的模块用的写操作：在调用方的事务里作废一个账号的登录（RevokeAccount），
// 如停用、删除账号时。和调用方在同一个事务里改的账号一起成、一起败。
//
// 表 tenant_refresh_token 归登录模块管，别的模块不要直接读写它。
//
// 这里不开事务，也不认数据库报的是什么错误，包一层就返回。返回了错误，调用方要让整个事务回滚：
// PostgreSQL 上出过错的事务不能再用。
//
// 写入时传入 iscope.Public.Transaction 回调收到的 ctx，各操作从中取同一个公共库句柄。
package txn
