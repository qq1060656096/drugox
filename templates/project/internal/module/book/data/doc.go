// Package data 是馆藏的数据层（对应 Kratos 的 data）：data.go 里是本模块仓储共用的 Data（业务库和缓存），
// book.go 的 bookRepo 实现 biz.BookRepo，通过 internal/infra/bizdb 读写表 books，详情读缓存（bin 见 Tenancy.CacheBin）。
package data
