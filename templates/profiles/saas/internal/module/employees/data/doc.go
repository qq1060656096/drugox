// Package data 是员工模块的数据层：data.go 里是仓储共用的 Data（公共库）和本模块分租户的方式 Tenancy，
// employee.go 的 employeeRepo 实现 biz.EmployeeRepo，读写公共库的表 tenant_employee。
//
// 读、改、删、数总数都从 rows 开始，它加上 tenant_id 的条件、去掉删了的行；新建时填上 tenant_id。漏了哪一处，
// 就会读到、改到别家的员工。
//
// 账号、角色、refresh token 的表不归本模块管，事务里用 account、roles、oauth 模块的 txn 包读写；建员工的插入在本模块的
// txn 包里。SQLite 的公共库只有一个连接，事务里只能调收 tx 的函数。
//
// 仓储收发业务对象 biz.Employee；表的一行 record 只在本包里用。账号和角色上的几项这里不填，由 biz 在事务外面查。
package data
