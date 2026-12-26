// Package data 是角色模块的数据层：data.go 里是仓储共用的 Data（公共库）和本模块分租户的方式 Tenancy，
// role.go 的 roleRepo 实现 biz.RoleRepo，读写表 tenant_role，读表 tenant_account_role。
//
// 两张表都在公共库里，按 tenant_id 分租户：internal/infra/idb 不替查询加条件，读写角色从 rows 开始，
// 读分配从 assignments 开始，漏了就会读到、改到别家的数据。
//
// 仓储收发业务对象 biz.Role；表的一行 record、accountRoleRecord 只在本包里用。时间由 biz 给，这里不填。
// 改分配的写操作在 txn 包里，别的模块也在自己的事务里用它。
package data
