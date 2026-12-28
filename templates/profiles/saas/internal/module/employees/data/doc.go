// Package data 是员工模块的数据层。仓储用 idb.Public.DB 从 ctx 取公共库。
// employee.go 的 employeeRepo 实现 biz.EmployeeRepo，读写公共库的表 tenant_employee。
//
// 读、改、删、数总数都从 rows 开始，它加上 tenant_id 的条件、去掉删了的行；新建时填上 tenant_id。漏了哪一处，
// 就会读到、改到别家的员工。
//
// 账号、角色和会话由服务调用相应模块的用例管理。表的一行 record 只在本包里用。
package data
