// Package txn 是 verification 模块给其他模块（如注册租户）用的操作：在调用方的事务里把验证码标成用掉。
// 表 verification_code 归 verification 模块管，其他模块不要直接读写。
//
// 先在事务外用 verification.NewUsecase 返回的 CodeUsecase.CheckCode 验验证码，拿到它的 ID，
// 再在自己的事务里调用 Consume。调用方的事情没办成时事务回滚，验证码跟着变回没用过，没过期就还能再用。
//
// 写入时传入 iscope.Public.Transaction 回调收到的 ctx，各操作从中取同一个公共库句柄。
package txn
