// Package data 是租户模块的数据层。仓储用 idb.Public.DB 从 ctx 取公共库。tenant.go 的 tenantRepo 实现
// biz.TenantRepo，读表 tenant；database.go 的 databaseRepo 实现 biz.DatabaseRepo，读写表 business_database；
// register.go 的 registerRepo 实现 biz.RegisterRepo，选择业务库、领取租户编号并保存租户。
//
// 这两张表记的就是租户和业务库本身，不分租户。
// 仓储收发业务对象；表的一行 record、databaseRecord 只在本包里用，toBiz 只换形状。时间由 biz 给，这里不填。
package data
