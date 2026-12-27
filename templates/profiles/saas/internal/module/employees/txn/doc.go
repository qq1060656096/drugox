// Package txn 是员工模块给别的模块在它们的事务里用的写操作：Create 建员工。
//
// 只往员工表插一行，员工的登录账号要先用 account 模块的 txn 包建好。本模块建员工时也用它，插入员工只写在这一处。
// 从 ctx 取调用方的公共库事务，租户 ID 用 NewEmployee.TenantID，注册租户时也能调用。
package txn
