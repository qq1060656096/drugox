// Package txn 是账号模块给别的模块用的写操作，都在调用方的事务里做，和调用方在同一个事务里写的别的记录
// 一起成、一起败：
//
//   - CreateInternal：建账号，如注册租户时建这家的第一个账号；
//   - SetStatus、Delete：停用、启用、软删账号；Enabled：查账号能不能用。停用、删除账号时，同一个事务里再用
//     oauth 模块的 txn.RevokeAccount 作废它的登录，重新启用停用的账号时再调一次（见 SetStatus）。
//
// 表 tenant_account 归账号模块管，别的模块不要直接读写它：建、改账号用这里的函数，找账号用 account.NewUsecase。
// 这里只管内部账号，删了的账号当作没有。
//
// 账号模块别的读写都从 ctx 里取租户，这里是唯一的例外：注册时租户刚建好，ctx 里还没有它，
// 所以是哪家租户由参数明说（NewAccount.TenantID、各函数的 tenantID）。
//
// 这里不开事务，也不认数据库报的是什么错误，包一层就返回。返回了错误，调用方要让整个事务回滚：
// PostgreSQL 上出过错的事务不能再用。
//
// 写入时传入 iscope.Public.Transaction 回调收到的 ctx，各操作从中取同一个公共库句柄。
package txn
