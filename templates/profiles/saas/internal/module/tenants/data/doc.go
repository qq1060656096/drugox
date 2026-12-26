// Package data 是租户模块的数据层：data.go 里是各仓储共用的 Data（公共库），tenant.go 的 tenantRepo 实现
// biz.TenantRepo，读表 tenant；database.go 的 databaseRepo 实现 biz.DatabaseRepo，读写表 business_database；
// register.go 的 registerRepo 实现 biz.RegisterRepo，在一个事务里注册租户：表 tenant 自己写，
// 用掉验证码、建第一个账号、建管理员角色分给它、建它的员工资料，用 verification、account、roles、employees
// 模块的 txn 包。
//
// 这两张表记的就是租户和业务库本身，不分租户，直接用应用的默认库 a.DB.MustDefault()，不经过 idb。
// 仓储收发业务对象；表的一行 record、databaseRecord 只在本包里用，toBiz 只换形状。时间由 biz 给，这里不填。
package data
