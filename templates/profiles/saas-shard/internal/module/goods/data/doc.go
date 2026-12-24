// Package data 是商品模块的数据层：data.go 里是仓储共用的 Data（业务库）和本模块分租户的方式 Tenancy，
// goods.go 的 goodsRepo 实现 biz.GoodsRepo，读写业务库的表 goods。
//
// internal/infra/idb 按 ctx 里的租户选好业务库，但一个业务库里有好几家租户：读、改、删、数总数都从 rows 开始，
// 它加上 tenant_id 的条件；新建时填上 tenant_id。漏了哪一处，就会读到、改到别家的商品。
//
// 仓储收发业务对象 biz.Goods；表的一行 record 只在本包里用，toRecord、toBiz 只换形状，时间和默认状态由 biz 算好。
// 租户 ID 只在 record 里，业务对象没有它。
package data
